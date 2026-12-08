package quota

import (
	"encoding/json"
	"errors"
	"time"

	"miya/internal/agent/quota"
)

type usageReplyData struct {
	Status  string
	Command struct {
		Data *struct {
			Groups []struct {
				Name    string
				Buckets []struct {
					Name              string
					Window            string
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
				}
			}
		}
	}
}

func decodeUsage(data []byte) (usageReplyData, error) {
	var reply usageReplyData
	if err := json.Unmarshal(data, &reply); err != nil {
		return reply, errors.New("Unrecognized Antigravity usage data. Check CLI sign-in.")
	}
	if reply.Status != "SUCCESS" || reply.Command.Data == nil {
		return reply, errors.New("Antigravity returned no quota. Check CLI sign-in.")
	}
	return reply, nil
}

func quotaWindows(reply usageReplyData) ([]quota.Window, error) {
	var windows []quota.Window
	groups := reply.Command.Data.Groups
	for _, group := range groups {
		for _, b := range group.Buckets {
			if b.RemainingFraction == nil {
				continue
			}
			w := quota.Window{Name: b.Name, Used: quota.Percent((1 - *b.RemainingFraction) * 100)}
			switch b.Window {
			case "5h":
				w.Name, w.DurationMins = "5 hours", 300
			case "weekly":
				w.Name, w.DurationMins = "7 days", 10080
			}
			if len(groups) > 1 && group.Name != "" {
				w.Name = group.Name + quota.WindowGroupSeparator + w.Name
			}
			if reset, err := time.Parse(time.RFC3339, b.ResetTime); err == nil {
				w.ResetsAt = reset.Unix()
				w.Reset = quota.FormatResetTime(w.ResetsAt)
			}
			windows = append(windows, w)
		}
	}
	if len(windows) == 0 {
		return nil, errors.New("Subscription quota is unavailable for this account")
	}
	return windows, nil
}
