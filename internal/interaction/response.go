package interaction

import (
	"fmt"
	"strings"
)

func ValidateResponse(request Request, reply Response) error {
	switch request.Kind() {
	case Questions:
		if reply.Action == Skip {
			return nil
		}
		if reply.Action != Submit {
			return fmt.Errorf("Invalid answer")
		}
		remaining := len(reply.Answers) + len(reply.MultiAnswers)
		for _, q := range request.Questions {
			_, single := reply.Answers[q.ID]
			_, multi := reply.MultiAnswers[q.ID]
			if !single && !multi && q.Optional {
				continue
			}
			if single == multi || q.MultiSelect != multi {
				return fmt.Errorf("Answer all questions")
			}
			remaining--
			if q.MultiSelect {
				values := reply.MultiAnswers[q.ID]
				if len(values) == 0 {
					return fmt.Errorf("Answer all questions")
				}
				seen := map[string]bool{}
				custom := false
				for _, value := range values {
					if strings.TrimSpace(value) == "" || seen[value] || (!q.HasOption(value) && (q.OptionsOnly || custom)) {
						return fmt.Errorf("Invalid answer")
					}
					seen[value] = true
					custom = custom || !q.HasOption(value)
				}
				continue
			}
			if q.OptionsOnly && !q.HasOption(reply.Answers[q.ID]) {
				return fmt.Errorf("Invalid answer")
			}
			if strings.TrimSpace(reply.Answers[q.ID]) == "" {
				return fmt.Errorf("Answer all questions")
			}
		}
		if remaining != 0 {
			return fmt.Errorf("Invalid answer")
		}
	case Form:
		switch reply.Action {
		case Allow, Submit:
			if request.Mode != "url" {
				if reply.Content == nil {
					return fmt.Errorf("Complete the form")
				}
				return ValidateForm(request.RequestedSchema, reply.Content)
			}
		case Decline, Cancel:
		default:
			return fmt.Errorf("Invalid form action")
		}
	default:
		if reply.Action != Allow && reply.Action != Decline && reply.Action != Cancel {
			return fmt.Errorf("Invalid approval action")
		}
		if reply.Remember && (reply.Action != Allow || !request.AllowSession) {
			return fmt.Errorf("Always allow in this conversation is not supported for this request")
		}
	}
	return nil
}
