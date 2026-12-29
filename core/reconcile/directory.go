package reconcile

import (
	"context"
	"errors"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// DirectoryManagers answers the identity provider's managers of people and
// groups: identity.ErrUnsupported when they're managed elsewhere,
// ErrProviderNotReady while it can't be reached.
type DirectoryManagers func() (identity.PeopleManager, identity.GroupManager, error)

// DirectoryCleanups remove at the identity provider the people, groups and
// memberships whose removal an Approval recorded (ADR 0037). Each answers nil
// only once it's gone, so the Approval is Verified after that.
func DirectoryCleanups(managers DirectoryManagers) map[resource.Kind]CleanupFunc {
	return map[resource.Kind]CleanupFunc{
		resource.KindPerson: func(ctx context.Context, ref resource.ApprovalRef) error {
			pm, _, err := managers()
			if err != nil {
				return err
			}
			return pm.RemovePerson(ctx, ref.ID)
		},
		resource.KindGroup: func(ctx context.Context, ref resource.ApprovalRef) error {
			_, gm, err := managers()
			if err != nil {
				return err
			}
			return gm.RemoveGroup(ctx, ref.ID)
		},
		resource.KindGroupMembership: func(ctx context.Context, ref resource.ApprovalRef) error {
			group, person, ok := resource.SplitMembershipID(ref.ID)
			if !ok {
				return fmt.Errorf("directory: %q isn't a membership", ref.ID)
			}
			_, gm, err := managers()
			if err != nil {
				return err
			}
			if err := gm.RemoveMember(ctx, group, person); !errors.Is(err, identity.ErrUnknownGroup) && !errors.Is(err, identity.ErrUnknownSubject) {
				return err
			}
			return nil // one of the two is gone, and the membership with it
		},
	}
}
