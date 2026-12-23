package decision

const defaultApprover = "security"

// strictness orders what a policy can ask for, from loosest to strictest.
type strictness int

const (
	allowed strictness = iota
	allowedWithNotice
	needsCleaning
	needsApproval
	blocked
)
