package desktopui

import "miya/internal/chat/model"

// SplitAxis defines the orientation of an internal split branch in the pane tree.
type SplitAxis int

const (
	// SplitHorizontal places First and Second side-by-side (left / right).
	SplitHorizontal SplitAxis = iota
	// SplitVertical stacks First and Second vertically (top / bottom).
	SplitVertical
)

const (
	paneMinRatio             float32 = 0.15
	paneMaxRatio             float32 = 0.85
	delegationMasterRatio    float32 = 0.58
	maxAutoDelegationSubtask         = 4
)

// PaneNode is either a leaf holding one conversation slot or an internal split
// branch dividing its space between First and Second along Axis.
type PaneNode struct {
	ID        int
	Axis      SplitAxis
	Ratio     float32
	First     *PaneNode
	Second    *PaneNode
	ThreadID  int
	Workspace string
	Delegated bool
}

// DelegationPaneSpec describes one secondary delegated subtask pane.
type DelegationPaneSpec struct {
	ThreadID  int
	Workspace string
}

// IsLeaf reports whether n represents a single conversation pane.
func (n *PaneNode) IsLeaf() bool {
	return n != nil && n.First == nil && n.Second == nil
}

// PaneLayout manages the desktop workspace's binary split tree of sessions.
// Every leaf carries a stable ID so drag-to-reorder and split/close transitions
// animate smoothly across parents with matched geometry.
type PaneLayout struct {
	Root            *PaneNode
	ActiveID        int
	ZoomedID        int
	DelegationOwner int // parent thread ID when in auto master-detail delegation layout
	nextID          int
}

// NewPaneLayout starts a workspace with a single pane bound to threadID.
func NewPaneLayout(threadID int, workspace string) *PaneLayout {
	l := &PaneLayout{}
	leaf := l.newLeaf(threadID, workspace)
	l.Root = leaf
	l.ActiveID = leaf.ID
	return l
}

func (l *PaneLayout) allocID() int {
	l.nextID++
	return l.nextID
}

func (l *PaneLayout) newLeaf(threadID int, workspace string) *PaneNode {
	return &PaneNode{
		ID:        l.allocID(),
		ThreadID:  threadID,
		Workspace: workspace,
	}
}

// Ensure guarantees the layout has a valid root and active leaf.
func (l *PaneLayout) Ensure(threadID int, workspace string) *PaneNode {
	if l.Root == nil {
		leaf := l.newLeaf(threadID, workspace)
		l.Root = leaf
		l.ActiveID = leaf.ID
		return leaf
	}
	if active := l.Find(l.ActiveID); active != nil && active.IsLeaf() {
		return active
	}
	first := firstLeaf(l.Root)
	if first != nil {
		l.ActiveID = first.ID
	}
	return first
}

// Count returns the number of open leaf panes.
func (l *PaneLayout) Count() int {
	if l == nil || l.Root == nil {
		return 0
	}
	return countLeaves(l.Root)
}

// IsMulti reports whether more than one pane is open.
func (l *PaneLayout) IsMulti() bool { return l != nil && l.Count() > 1 }

// Active returns the currently focused leaf pane.
func (l *PaneLayout) Active() *PaneNode {
	if l == nil || l.Root == nil {
		return nil
	}
	if n := l.Find(l.ActiveID); n != nil && n.IsLeaf() {
		return n
	}
	return firstLeaf(l.Root)
}

// Find locates any node (leaf or branch) by ID.
func (l *PaneLayout) Find(id int) *PaneNode {
	if l == nil || id <= 0 {
		return nil
	}
	return findNode(l.Root, id)
}

// FindByThread locates the first leaf currently displaying threadID.
func (l *PaneLayout) FindByThread(threadID int) *PaneNode {
	if l == nil || threadID <= 0 {
		return nil
	}
	for _, leaf := range l.Leaves() {
		if leaf.ThreadID == threadID {
			return leaf
		}
	}
	return nil
}

// Leaves returns all open panes in left-to-right, top-to-bottom traversal order.
func (l *PaneLayout) Leaves() []*PaneNode {
	if l == nil || l.Root == nil {
		return nil
	}
	var out []*PaneNode
	collectLeaves(l.Root, &out)
	return out
}

// Split divides targetID along axis, keeping targetID as First and creating a
// new leaf as Second. Returns the newly created leaf, or nil if targetID is not
// a valid leaf.
func (l *PaneLayout) Split(targetID int, axis SplitAxis, newThreadID int, workspace string) *PaneNode {
	if l == nil || l.Root == nil {
		return nil
	}
	ptr := findNodePtr(&l.Root, targetID)
	if ptr == nil || !(*ptr).IsLeaf() {
		return nil
	}
	existing := *ptr
	created := l.newLeaf(newThreadID, workspace)
	branch := &PaneNode{
		ID:     l.allocID(),
		Axis:   axis,
		Ratio:  0.5,
		First:  existing,
		Second: created,
	}
	*ptr = branch
	l.ZoomedID = 0
	l.ActiveID = created.ID
	return created
}

// Close removes targetID and collapses its parent branch into the surviving
// sibling so neighboring panes seamlessly expand to reclaim its space.
// Returns false when only one pane remains or targetID is not a leaf.
func (l *PaneLayout) Close(targetID int) bool {
	if l == nil || l.Root == nil || l.Count() <= 1 {
		return false
	}
	parent, isFirst := findParent(l.Root, targetID)
	if parent == nil {
		return false
	}
	var survivor *PaneNode
	if isFirst {
		survivor = parent.Second
	} else {
		survivor = parent.First
	}
	parentPtr := findNodePtr(&l.Root, parent.ID)
	if parentPtr == nil {
		return false
	}
	*parentPtr = survivor
	if l.ZoomedID == targetID || !l.IsMulti() {
		l.ZoomedID = 0
	}
	if !l.IsMulti() {
		l.DelegationOwner = 0
		if l.Root != nil {
			l.Root.Delegated = false
		}
	}
	if l.ActiveID == targetID {
		if next := firstLeaf(survivor); next != nil {
			l.ActiveID = next.ID
		}
	}
	return true
}

// Swap exchanges the positions of two leaf panes in the tree while keeping each
// leaf's stable ID, thread binding, and workspace intact so UI transitions can
// glide them smoothly into each other's slots.
func (l *PaneLayout) Swap(idA, idB int) bool {
	if l == nil || l.Root == nil || idA == idB || idA <= 0 || idB <= 0 {
		return false
	}
	ptrA := findNodePtr(&l.Root, idA)
	ptrB := findNodePtr(&l.Root, idB)
	if ptrA == nil || ptrB == nil || !(*ptrA).IsLeaf() || !(*ptrB).IsLeaf() {
		return false
	}
	*ptrA, *ptrB = *ptrB, *ptrA
	return true
}

// Resize adjusts a branch node's split ratio, clamped to safe bounds.
func (l *PaneLayout) Resize(branchID int, ratio float32) bool {
	node := l.Find(branchID)
	if node == nil || node.IsLeaf() {
		return false
	}
	if ratio < paneMinRatio {
		ratio = paneMinRatio
	} else if ratio > paneMaxRatio {
		ratio = paneMaxRatio
	}
	node.Ratio = ratio
	return true
}

// ToggleZoom maximizes targetID over the canvas, or restores the full split
// tree when already zoomed.
func (l *PaneLayout) ToggleZoom(targetID int) {
	if l == nil || !l.IsMulti() {
		l.ZoomedID = 0
		return
	}
	if l.ZoomedID == targetID {
		l.ZoomedID = 0
		return
	}
	if n := l.Find(targetID); n != nil && n.IsLeaf() {
		l.ZoomedID = targetID
		l.ActiveID = targetID
	}
}

// CycleActive advances focus through open panes by step (+1 or -1).
func (l *PaneLayout) CycleActive(step int) *PaneNode {
	leaves := l.Leaves()
	if len(leaves) == 0 {
		return nil
	}
	idx := 0
	for i, leaf := range leaves {
		if leaf.ID == l.ActiveID {
			idx = i
			break
		}
	}
	next := leaves[(idx+step%len(leaves)+len(leaves))%len(leaves)]
	l.ActiveID = next.ID
	if l.ZoomedID != 0 {
		l.ZoomedID = next.ID
	}
	return next
}

// SyncActiveThread updates the active leaf's thread and workspace binding.
func (l *PaneLayout) SyncActiveThread(threadID int, workspace string) {
	if l == nil {
		return
	}
	active := l.Ensure(threadID, workspace)
	active.ThreadID = threadID
	if workspace != "" {
		active.Workspace = workspace
	}
}

// ApplyGrid replaces the layout with a balanced rows x cols split tree,
// keeping the active thread or unsent draft first, followed by recent threads.
func (l *PaneLayout) ApplyGrid(rows, cols int, activeThreadID int, keepDraft bool, seedThreads []model.Thread, defaultWorkspace string) {
	if rows < 1 {
		rows = 1
	}
	if cols < 1 {
		cols = 1
	}
	total := rows * cols
	type slot struct {
		tid int
		ws  string
	}
	slots := make([]slot, 0, total)
	seen := map[int]bool{}
	if keepDraft {
		slots = append(slots, slot{ws: defaultWorkspace})
	} else if activeThreadID > 0 {
		ws := defaultWorkspace
		for _, t := range seedThreads {
			if t.ID == activeThreadID {
				if t.Project != "" {
					ws = t.Project
				}
				break
			}
		}
		slots = append(slots, slot{tid: activeThreadID, ws: ws})
		seen[activeThreadID] = true
	}
	for _, t := range seedThreads {
		if len(slots) >= total {
			break
		}
		if t.ID == 0 || seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		ws := defaultWorkspace
		if t.Project != "" {
			ws = t.Project
		}
		slots = append(slots, slot{tid: t.ID, ws: ws})
	}
	for len(slots) < total {
		slots = append(slots, slot{tid: 0, ws: defaultWorkspace})
	}

	// Build each row as a balanced horizontal chain so resizing or closing any
	// pane behaves naturally like a recursive split tree.
	rowNodes := make([]*PaneNode, rows)
	idx := 0
	for r := 0; r < rows; r++ {
		leaves := make([]*PaneNode, cols)
		for c := 0; c < cols; c++ {
			leaves[c] = l.newLeaf(slots[idx].tid, slots[idx].ws)
			idx++
		}
		rowNodes[r] = l.buildChain(SplitHorizontal, leaves)
	}
	l.Root = l.buildChain(SplitVertical, rowNodes)
	l.ZoomedID = 0
	l.DelegationOwner = 0
	if first := firstLeaf(l.Root); first != nil {
		l.ActiveID = first.ID
	}
}

// ApplyDelegationLayout arranges the workspace into a master-detail split:
// mainThreadID occupies the full-height primary left column (~58%) while
// delegated subtasks stack vertically in the secondary right column (~42%).
// Existing leaf IDs are preserved for matching threads so running panes glide
// smoothly without remounting or losing scroll state.
func (l *PaneLayout) ApplyDelegationLayout(mainThreadID int, mainWorkspace string, subtasks []DelegationPaneSpec) bool {
	if mainThreadID <= 0 || len(subtasks) == 0 {
		return false
	}
	// Deduplicate subtasks and exclude the main thread itself.
	var clean []DelegationPaneSpec
	seen := map[int]bool{mainThreadID: true}
	for _, st := range subtasks {
		if st.ThreadID <= 0 || seen[st.ThreadID] {
			continue
		}
		seen[st.ThreadID] = true
		clean = append(clean, st)
	}
	if len(clean) == 0 {
		return false
	}

	// Preserve current master/detail ratio if already showing this owner's layout.
	ratio := delegationMasterRatio
	if l.DelegationOwner == mainThreadID && l.Root != nil && !l.Root.IsLeaf() && l.Root.Axis == SplitHorizontal {
		ratio = l.Root.Ratio
	}

	// Check if topology and thread bindings are already identical.
	if l.DelegationOwner == mainThreadID && l.Root != nil && !l.Root.IsLeaf() &&
		l.Root.Axis == SplitHorizontal && l.Root.First != nil && l.Root.First.IsLeaf() &&
		l.Root.First.ThreadID == mainThreadID {
		var curSubs []*PaneNode
		collectLeaves(l.Root.Second, &curSubs)
		if len(curSubs) == len(clean) {
			same := true
			for i, leaf := range curSubs {
				if leaf.ThreadID != clean[i].ThreadID {
					same = false
					break
				}
			}
			if same {
				return false
			}
		}
	}

	// Reuse existing leaf nodes (and their stable IDs) where thread IDs match.
	existingByThread := map[int]*PaneNode{}
	for _, leaf := range l.Leaves() {
		if leaf.ThreadID > 0 {
			if _, ok := existingByThread[leaf.ThreadID]; !ok {
				existingByThread[leaf.ThreadID] = leaf
			}
		}
	}
	reuseOrNew := func(tid int, ws string, delegated bool) *PaneNode {
		if prev := existingByThread[tid]; prev != nil {
			prev.First, prev.Second = nil, nil
			prev.Delegated = delegated
			if ws != "" {
				prev.Workspace = ws
			}
			return prev
		}
		leaf := l.newLeaf(tid, ws)
		leaf.Delegated = delegated
		return leaf
	}

	mainLeaf := reuseOrNew(mainThreadID, mainWorkspace, false)
	subLeaves := make([]*PaneNode, len(clean))
	for i, st := range clean {
		ws := st.Workspace
		if ws == "" {
			ws = mainWorkspace
		}
		subLeaves[i] = reuseOrNew(st.ThreadID, ws, true)
	}
	rightTree := l.buildChain(SplitVertical, subLeaves)

	rootID := l.allocID()
	if l.Root != nil && !l.Root.IsLeaf() && l.Root.Axis == SplitHorizontal {
		rootID = l.Root.ID
	}
	l.Root = &PaneNode{
		ID:     rootID,
		Axis:   SplitHorizontal,
		Ratio:  ratio,
		First:  mainLeaf,
		Second: rightTree,
	}
	l.DelegationOwner = mainThreadID
	l.ZoomedID = 0
	// Keep focus where the user already is if that leaf survived; otherwise
	// keep focus on the main conversation so background delegations never steal focus.
	if cur := l.Find(l.ActiveID); cur == nil || !cur.IsLeaf() {
		l.ActiveID = mainLeaf.ID
	}
	return true
}

// ResetSingle collapses the layout back to a single pane holding the active thread.
func (l *PaneLayout) ResetSingle(threadID int, workspace string) {
	leaf := l.newLeaf(threadID, workspace)
	l.Root = leaf
	l.ActiveID = leaf.ID
	l.ZoomedID = 0
	l.DelegationOwner = 0
}

func (l *PaneLayout) buildChain(axis SplitAxis, nodes []*PaneNode) *PaneNode {
	if len(nodes) == 0 {
		return nil
	}
	if len(nodes) == 1 {
		return nodes[0]
	}
	mid := len(nodes) / 2
	left := l.buildChain(axis, nodes[:mid])
	right := l.buildChain(axis, nodes[mid:])
	return &PaneNode{
		ID:     l.allocID(),
		Axis:   axis,
		Ratio:  float32(mid) / float32(len(nodes)),
		First:  left,
		Second: right,
	}
}

func countLeaves(n *PaneNode) int {
	if n == nil {
		return 0
	}
	if n.IsLeaf() {
		return 1
	}
	return countLeaves(n.First) + countLeaves(n.Second)
}

func firstLeaf(n *PaneNode) *PaneNode {
	if n == nil {
		return nil
	}
	if n.IsLeaf() {
		return n
	}
	if f := firstLeaf(n.First); f != nil {
		return f
	}
	return firstLeaf(n.Second)
}

func collectLeaves(n *PaneNode, out *[]*PaneNode) {
	if n == nil {
		return
	}
	if n.IsLeaf() {
		*out = append(*out, n)
		return
	}
	collectLeaves(n.First, out)
	collectLeaves(n.Second, out)
}

func findNode(n *PaneNode, id int) *PaneNode {
	if n == nil {
		return nil
	}
	if n.ID == id {
		return n
	}
	if found := findNode(n.First, id); found != nil {
		return found
	}
	return findNode(n.Second, id)
}

func findNodePtr(ptr **PaneNode, id int) **PaneNode {
	if ptr == nil || *ptr == nil {
		return nil
	}
	if (*ptr).ID == id {
		return ptr
	}
	if found := findNodePtr(&(*ptr).First, id); found != nil {
		return found
	}
	return findNodePtr(&(*ptr).Second, id)
}

func findParent(n *PaneNode, childID int) (*PaneNode, bool) {
	if n == nil || n.IsLeaf() {
		return nil, false
	}
	if n.First != nil && n.First.ID == childID {
		return n, true
	}
	if n.Second != nil && n.Second.ID == childID {
		return n, false
	}
	if p, ok := findParent(n.First, childID); p != nil {
		return p, ok
	}
	return findParent(n.Second, childID)
}
