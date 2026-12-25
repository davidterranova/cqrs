package eventsourcing

// UniqueValue is a value that at most one aggregate holds at a time, within a scope such as "user.email".
// It is stored outside the events: give a keyed hash for personal data, normalised beforehand.
type UniqueValue struct {
	Scope string
	Value string
}

// UniqueClaimer is an event that takes values for its aggregate. Saving it fails with ErrUniqueValueTaken,
// storing nothing, when another aggregate holds one. Claiming a value the aggregate holds does nothing.
type UniqueClaimer interface {
	UniqueClaims() []UniqueValue
}

// UniqueReleaser is an event that gives values back. They are released before the claims of the same event,
// and only when its aggregate holds them.
type UniqueReleaser interface {
	UniqueReleases() []UniqueValue
}
