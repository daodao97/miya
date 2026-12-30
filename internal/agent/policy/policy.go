package policy

// Read and Edit are set only by automations and delegations that declare an
// access level; the composer and settings offer the other three.
// Normalize keeps them so later messages of such a run keep its level.
const (
	Read  = "read"
	Query = "query"
	Edit  = "edit"
)

func Normalize(policy string) string {
	switch policy {
	case "on-request", "on-failure", "never", Read, Query, Edit:
		return policy
	default:
		return "on-request"
	}
}

// Unattended reports whether policy belongs to an automation or delegated
// read/edit access level, whose approval requests Miya answers itself instead
// of waiting for a person.
func Unattended(policy string) bool { return policy == Read || policy == Edit }

// Restricted reports whether policy narrows a delegated worker below general
// interactive permissions (including online read-only query mode).
func Restricted(policy string) bool { return policy == Read || policy == Query || policy == Edit }
