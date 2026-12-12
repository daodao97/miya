package interaction

import (
	"slices"
	"strings"
)

// QuestionDraft keeps a write-in independent of checked options. Labels can
// themselves contain commas, so keep them separate until native encoding.
type QuestionDraft struct {
	Text    map[string]string
	checked map[string][]string
}

func NewQuestionDraft(questions []Question) *QuestionDraft {
	d := &QuestionDraft{Text: map[string]string{}, checked: map[string][]string{}}
	for _, q := range questions {
		if q.Prefill != "" {
			d.Text[q.ID] = q.Prefill
		}
	}
	return d
}

func (d *QuestionDraft) Selected(q Question, label string) bool {
	if q.MultiSelect {
		return slices.Contains(d.checked[q.ID], label)
	}
	return d.Text[q.ID] == label
}

func (d *QuestionDraft) Choose(q Question, label string) {
	if !q.MultiSelect {
		d.Text[q.ID] = label
		return
	}
	values := d.checked[q.ID]
	if i := slices.Index(values, label); i >= 0 {
		d.checked[q.ID] = slices.Delete(values, i, i+1)
	} else {
		d.checked[q.ID] = append(values, label)
	}
}

func (d *QuestionDraft) WriteIn(q Question) string {
	v := d.Text[q.ID]
	if !q.MultiSelect && q.HasOption(v) {
		return ""
	}
	return v
}

type Progress struct {
	Answered int
	Complete bool
}

func (d *QuestionDraft) Progress(questions []Question) Progress {
	p := Progress{Complete: true}
	for _, q := range questions {
		if strings.TrimSpace(d.Text[q.ID]) != "" || len(d.checked[q.ID]) > 0 {
			p.Answered++
		} else if !q.Optional {
			p.Complete = false
		}
	}
	return p
}

func (d *QuestionDraft) Response(questions []Question) Response {
	r := Response{Action: Submit, Answers: map[string]string{}}
	for _, q := range questions {
		text := d.Text[q.ID]
		if q.Optional && strings.TrimSpace(text) == "" && len(d.checked[q.ID]) == 0 {
			continue
		}
		if !q.MultiSelect {
			r.Answers[q.ID] = text
			continue
		}
		if r.MultiAnswers == nil {
			r.MultiAnswers = map[string][]string{}
		}
		values := slices.Clone(d.checked[q.ID])
		if strings.TrimSpace(text) != "" && !slices.Contains(values, text) {
			values = append(values, text)
		}
		r.MultiAnswers[q.ID] = values
	}
	return r
}
