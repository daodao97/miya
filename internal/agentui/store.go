package agentui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"miya/internal/chat/model"
	"miya/internal/fsutil"
	"miya/internal/textutil"
)

const (
	Open       = "open"
	Submitted  = "submitted"
	Closed     = "closed"
	History    = "history"
	maxRecords = 64
	maxLive    = 8
)

type Owner struct {
	Ref       model.ThreadRef
	Workspace string
	Item      string
	Message   int
}

type Meta struct {
	PinnedProject string          `json:"pinnedProject,omitempty"`
	ID            string          `json:"id"`
	Ref           model.ThreadRef `json:"ref"`
	Item          string          `json:"item,omitempty"`
	Message       int             `json:"message,omitempty"`
	Title         string          `json:"title,omitempty"`
	Display       string          `json:"display"`
	Status        string          `json:"status"`
	Version       uint64          `json:"version"`
	Revision      uint64          `json:"revision"`
	Waiting       bool            `json:"waiting,omitempty"`
	Created       int64           `json:"created"`
}

type Event struct {
	Seq  uint64          `json:"seq,omitempty"`
	Name string          `json:"name,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
}

type Result struct {
	ID     string          `json:"id"`
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data,omitempty"`
	Events []Event         `json:"events,omitempty"`
	Cursor uint64          `json:"cursor,omitempty"`
}

type Request struct {
	ID      string          `json:"id"`
	Version uint64          `json:"version"`
	Action  string          `json:"action"`
	Name    string          `json:"name,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (m Meta) Request(action string) Request {
	return Request{ID: m.ID, Version: m.Version, Action: action}
}

type Reply struct {
	Revision  uint64    `json:"revision,omitempty"`
	Document  *Document `json:"document,omitempty"`
	RequestID string    `json:"requestId,omitempty"`
	Error     string    `json:"error,omitempty"`
}

type record struct {
	Meta
	Workspace string
	Doc       Document
	Answer    json.RawMessage
	Events    []Event
	Cursor    uint64
	src       *source
	wake      chan struct{}
}

// Store serializes mutations off the controller thread. Polling windows only
// read the immutable metadata index, never the HTML or the response payloads.
type Store struct {
	mu      sync.Mutex
	dir     string
	records []*record
	index   atomic.Pointer[[]Meta]
	notify  func()
	done    chan struct{}
}

func New(dir string, notify func()) *Store {
	s := &Store{dir: dir, notify: notify, done: make(chan struct{})}
	if dir != "" {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".json") || !entry.Type().IsRegular() {
				continue
			}
			var r record
			b, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil || json.Unmarshal(b, &r) != nil || r.ID+".json" != entry.Name() || !r.Ref.Valid() {
				continue
			}
			if r.Status == Open {
				r.Status = History
			}
			r.Waiting = false
			r.Doc = Document{} // history is read on demand
			s.records = append(s.records, &r)
		}
		slices.SortFunc(s.records, func(a, b *record) int { return cmp.Compare(a.Created, b.Created) })
		s.publish()
	}
	return s
}

func (s *Store) Stop() {
	if s != nil {
		close(s.done)
	}
}

func (s *Store) List() []Meta {
	if s != nil {
		if p := s.index.Load(); p != nil {
			return *p
		}
	}
	return nil
}

func (s *Store) publish() {
	list := make([]Meta, 0, len(s.records))
	for _, r := range s.records {
		list = append(list, r.Meta)
	}
	s.index.Store(&list)
	if s.notify != nil {
		s.notify()
	}
}

func (s *Store) find(id string) *record {
	for _, r := range s.records {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (s *Store) save(r *record) error {
	if s.dir == "" {
		return nil
	}
	return fsutil.WritePrivateJSON(filepath.Join(s.dir, r.ID+".json"), r)
}

func (r *record) result(after uint64) Result {
	out := Result{ID: r.ID, Status: r.Status, Data: r.Answer, Cursor: r.Cursor}
	for _, e := range r.Events {
		if e.Seq > after {
			out.Events = append(out.Events, e)
		}
	}
	return out
}

func (s *Store) commit(r *record, next record) error {
	changed := r.Meta != next.Meta
	// Live events are transient. Avoid rewriting a large document for every slider move or poll.
	if changed {
		if err := s.save(&next); err != nil {
			return err
		}
	}
	if s.dir != "" && next.Status != Open {
		next.Doc = Document{}
	}
	notifyWaiter := next.Status != Open || next.Cursor != r.Cursor
	*r = next
	if r.wake != nil && notifyWaiter {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
	if changed {
		s.publish()
	}
	return nil
}

var errInactive = errors.New("UI is no longer active in this conversation")

func (s *Store) checkCapacity(ref model.ThreadRef) error {
	n := 0
	for _, r := range s.records {
		if r.Ref == ref && r.Status == Open {
			n++
		}
	}
	if n >= maxLive {
		return errors.New("close an existing UI first (8 active per conversation)")
	}
	return nil
}

func (s *Store) document(r *record) (Document, error) {
	if r.Doc.HTML != "" || s.dir == "" {
		return r.Doc, nil
	}
	raw, err := os.ReadFile(filepath.Join(s.dir, r.ID+".json"))
	if err != nil {
		return Document{}, err
	}
	var saved record
	if json.Unmarshal(raw, &saved) != nil || saved.ID != r.ID || saved.Version != r.Version || saved.Ref != r.Ref || saved.Doc.HTML == "" {
		return Document{}, errInactive
	}
	return saved.Doc, nil
}

// Reopening starts another interaction with the saved bundle. Neither a
// previous WebView nor a file watcher may write into the new version.
func (s *Store) reopen(next *record) error {
	if next.wake != nil {
		return errors.New("the previous UI response is still being delivered")
	}
	if err := s.checkCapacity(next.Ref); err != nil {
		return err
	}
	doc, err := s.document(next)
	if err != nil {
		return err
	}
	next.Doc, next.src = doc, nil
	next.Status, next.Display = Open, "inline"
	next.Version++
	return nil
}

func (s *Store) Run(ctx context.Context, owner Owner, tool string, a Args) (Result, error) {
	owner.Ref = owner.Ref.Canonical()
	if !owner.Ref.Valid() {
		return Result{}, errors.New("UI requires a conversation with a session ID")
	}
	var doc Document
	var src *source
	if a.Path != "" {
		src = &source{root: owner.Workspace, file: a.Path, assets: a.Assets}
		var err error
		doc, err = src.read()
		if err != nil {
			return Result{}, err
		}
	} else {
		doc.HTML = a.HTML
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	var r *record
	if tool == "show_ui" {
		if err := s.checkCapacity(owner.Ref); err != nil {
			return Result{}, err
		}
		if len(s.records) >= maxRecords {
			i := slices.IndexFunc(s.records, func(other *record) bool { return other.Status != Open && other.PinnedProject == "" })
			if i < 0 {
				return Result{}, errors.New("too many active UIs")
			}
			if s.dir != "" {
				if err := os.Remove(filepath.Join(s.dir, s.records[i].ID+".json")); err != nil && !os.IsNotExist(err) {
					return Result{}, err
				}
			}
			s.records = slices.Delete(s.records, i, i+1)
		}
		r = &record{Workspace: owner.Workspace, Meta: Meta{ID: textutil.NewID(), Ref: owner.Ref, Item: owner.Item, Message: owner.Message, Display: "inline", Status: Open, Created: time.Now().UnixMilli()}}
	} else {
		r = s.find(a.ID)
		if r == nil || r.Ref != owner.Ref || r.Workspace != owner.Workspace {
			return Result{}, errInactive
		}
		// A poll or a late waiter still needs the previous result. Only
		// an explicit update starts another interaction from the agent.
		updatesPage := doc.HTML != "" || a.Data != nil || a.Title != "" || a.Display != ""
		if r.Status != Open && !updatesPage {
			return r.result(a.After), nil
		}
	}
	next := *r
	if next.Status != Open {
		if err := s.reopen(&next); err != nil {
			return Result{}, err
		}
	}
	if tool == "close_ui" {
		next.Status = Closed
		next.Waiting = false
	}
	if a.Display != "" {
		next.Display = a.Display
	}
	if a.Title != "" {
		next.Title = a.Title
	}
	if doc.HTML != "" {
		next.Version = r.Version + 1
		next.Doc = doc
		next.src = src
	}
	if a.Data != nil {
		next.Doc.Data = a.Data
		next.Revision++
	}
	if a.Wait || a.WaitEvent {
		if r.Waiting {
			return Result{}, errors.New("another call is already waiting for this UI")
		}
		next.Waiting = true
		next.wake = make(chan struct{}, 1)
	}
	if tool == "show_ui" {
		s.records = append(s.records, r)
	}
	if err := s.commit(r, next); err != nil {
		if tool == "show_ui" {
			s.records = s.records[:len(s.records)-1]
		}
		return Result{}, err
	}
	if src != nil {
		go s.watch(r.ID, src)
	}
	if !a.Wait && !a.WaitEvent {
		return r.result(a.After), nil
	}
	defer func() { r.Waiting = false; r.wake = nil; s.publish() }()
	for r.Status == Open && !(a.WaitEvent && r.Cursor > a.After) {
		ch := r.wake
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		case <-s.done:
		}
		s.mu.Lock()
		if r.Status == Open {
			select {
			case <-s.done:
				return Result{}, context.Canceled
			case <-ctx.Done():
				if a.Wait || tool == "show_ui" {
					r.Status = Closed
					_ = s.save(r)
				}
				return Result{}, ctx.Err()
			default:
			}
		}
	}
	return r.result(a.After), nil
}

// Client accepts a capability for one document version, never a path or tool.
func (s *Store) Client(q Request) (Reply, error) {
	if s == nil {
		return Reply{}, errInactive
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.find(q.ID)
	if r == nil || r.Version != q.Version {
		return Reply{}, errInactive
	}
	if q.Action == "pin" || q.Action == "unpin" {
		next := *r
		next.PinnedProject = ""
		if q.Action == "pin" {
			if r.Workspace == "" {
				return Reply{}, errInactive
			}
			next.PinnedProject = r.Workspace
		}
		// History is normally unloaded. Saving just its metadata would
		// overwrite the persisted HTML and data with an empty document.
		doc, err := s.document(r)
		if err != nil {
			return Reply{}, err
		}
		next.Doc = doc
		return Reply{}, s.commit(r, next)
	}
	if q.Action == "reopen" {
		if r.Status == Open {
			return Reply{}, nil
		}
		next := *r
		if err := s.reopen(&next); err != nil {
			return Reply{}, err
		}
		return Reply{}, s.commit(r, next)
	}
	if q.Action == "read" || q.Action == "data" {
		doc, err := s.document(r)
		if err != nil {
			return Reply{}, err
		}
		if q.Action == "data" {
			doc = Document{Data: doc.Data}
		}
		return Reply{Document: &doc, Revision: r.Revision}, nil
	}
	if r.Status != Open {
		return Reply{}, errInactive
	}
	if len(q.Data) > MaxData || len(q.Data) > 0 && !json.Valid(q.Data) {
		return Reply{}, errors.New("invalid UI payload")
	}
	next := *r
	switch q.Action {
	case "submit":
		next.Status = Submitted
		next.Answer = q.Data
		next.Waiting = false
	case "close":
		next.Status = Closed
		next.Waiting = false
	case "emit":
		if len(q.Name) == 0 || len(q.Name) > 80 {
			return Reply{}, errors.New("invalid event name")
		}
		next.Cursor++
		next.Events = append(slices.Clone(r.Events), Event{next.Cursor, q.Name, q.Data})
		total := 0
		for i := len(next.Events) - 1; i >= 0; i-- {
			total += len(next.Events[i].Data)
			if total > MaxData || len(next.Events)-i > 32 {
				next.Events = next.Events[i+1:]
				break
			}
		}
	default:
		return Reply{}, errors.New("unsupported UI operation")
	}
	return Reply{}, s.commit(r, next)
}

// A workspace preview follows saves for a bounded period. A replaced or
// closed document cannot be revived by an in-flight read.
func (s *Store) watch(id string, src *source) {
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	end := time.NewTimer(10 * time.Minute)
	defer end.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-end.C:
			return
		case <-ticker.C:
		}
		s.mu.Lock()
		r := s.find(id)
		active := r != nil && r.src == src && r.Status == Open
		s.mu.Unlock()
		if !active {
			return
		}
		if !src.changed() {
			continue
		}
		doc, err := src.read()
		if err != nil {
			continue
		}
		s.mu.Lock()
		if r.src == src && r.Status == Open && (r.Doc.HTML != doc.HTML || !reflect.DeepEqual(r.Doc.Assets, doc.Assets)) {
			next := *r
			doc.Data = r.Doc.Data
			next.Doc = doc
			next.Version++
			_ = s.commit(r, next)
		}
		s.mu.Unlock()
	}
}

func ForThread(list []Meta, source string, t model.Thread) []Meta {
	if len(list) == 0 || t.ServerID == "" {
		return nil
	}
	ref := model.ThreadRef{Source: source, Backend: model.ThreadAgent(t), ProfileID: t.ProfileID, SessionID: t.ServerID}
	var out []Meta
	ref = ref.Canonical()
	for _, m := range list {
		if m.Ref == ref {
			out = append(out, m)
		}
	}
	return out
}

// Shortcut always resolves through the original conversation and profile.
// A stale pin must not open another project's copy of a native session.
type Shortcut struct {
	Page     Meta
	ThreadID int
}

func Pinned(list []Meta, source, project string, threads []model.Thread) []Shortcut {
	if project == "" || len(list) == 0 {
		return nil
	}
	var out []Shortcut
	for _, m := range list {
		if m.PinnedProject != project {
			continue
		}
		for _, t := range threads {
			if t.ServerID == m.Ref.SessionID && len(ForThread([]Meta{m}, source, t)) != 0 {
				out = append(out, Shortcut{Page: m, ThreadID: t.ID})
				break
			}
		}
	}
	return out
}

// End releases a blocked tool when the agent stops. A deleted conversation
// also drops its persisted documents and invalidates outstanding views.
func (s *Store) End(ref model.ThreadRef, deleted bool) error {
	ref = ref.Canonical()
	if s == nil || !ref.Valid() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	changed := false
	s.records = slices.DeleteFunc(s.records, func(r *record) bool {
		if r.Ref != ref || !deleted && !r.Waiting {
			return false
		}
		r.Status = Closed
		r.Waiting = false
		changed = true
		if r.wake != nil {
			select {
			case r.wake <- struct{}{}:
			default:
			}
		}
		if deleted && s.dir != "" {
			if err := os.Remove(filepath.Join(s.dir, r.ID+".json")); err != nil && !os.IsNotExist(err) {
				errs = append(errs, err)
			}
		} else if !deleted {
			if err := s.save(r); err != nil {
				errs = append(errs, err)
			}
		}
		return deleted
	})
	if changed {
		s.publish()
	}
	return errors.Join(errs...)
}
