package appmodel

type RetryRequest struct {
	ThreadID, MessageID int
	// Only an explicit profile switch overrides the failed turn's session.
	Agent, ProfileID      string
	Model, Effort, Policy string
	ExplicitSettings      bool
}
