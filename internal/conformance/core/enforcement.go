package core

// RunRollback is the `check.rollback` that was active in a run. The run manifest and the summary record it.
type RunRollback struct {
	Reason       string `json:"reason"`
	AuthorizedBy string `json:"authorizedBy"`
	Expires      string `json:"expires"`
	// Message says what the rollback did to the run.
	Message string `json:"message"`
}
