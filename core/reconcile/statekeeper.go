package reconcile

import "context"

// StateKeeper is the optional part of the Secrets and Identity capabilities
// that lets a platform backup copy their data (spec 038 plan decision 5).
// The data is copied as files, with the service stopped, so nothing writes
// during the copy. A provider without it can't be part of a platform
// backup, and the backup says so (ReasonPartUnsupported).
//
// Each call may be repeated, and none waits for the service: the caller
// asks State until it's as it should be. Setting the capability up starts a
// service that a stop left behind.
type StateKeeper interface {
	// StateVolumes are all the volumes that hold the service's data.
	StateVolumes() []StateVolume
	// StateVersion is the version of what serves the data. A restore
	// refuses data of a newer one.
	StateVersion() string
	StopState(ctx context.Context) error
	StartState(ctx context.Context) error
	State(ctx context.Context) (StateService, error)
}

// StateVolume is one volume of a service's data. Name is its name in a
// backup and never changes; Partition and Claim say where it is on the
// platform, and are opaque to core.
type StateVolume struct {
	Name      string
	Partition string
	Claim     string
}

// StateService is what runs of a service.
type StateService struct {
	// Stopped is true when nothing of it runs and nothing will be started,
	// so its files can't change.
	Stopped bool
	// Serving is true when it answers requests.
	Serving bool
}

// ReasonPartUnsupported: the platform backup needs a part that its
// capability's provider can't give.
const ReasonPartUnsupported = "PartUnsupported"
