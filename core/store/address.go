package store

// GivenAddress is what a Deployment's open port is reached at: one label
// under the domain apps are published on.
type GivenAddress struct {
	Label string
	// WithPort says the port's name is in it.
	WithPort bool
	// Former are the names it had before, the newest first. They still work.
	Former []string
}
