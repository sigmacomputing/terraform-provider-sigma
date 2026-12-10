package user_attributes

import (
	"context"
	"fmt"

	"github.com/sigmacomputing/terraform-provider-sigma/internal/client"
)

// uaWriteKey serializes every assignment write on one user attribute.
func uaWriteKey(uaID string) string { return "ua-write:" + uaID }

// writeAssignment POSTs under the per-UA lock and confirms the value landed,
// re-POSTing once. Sigma drops concurrent assignment writes yet returns 200.
func writeAssignment(ctx context.Context, c *client.Client, uaID string, post func() error, landed func() (bool, error)) error {
	return c.WithKeyLock(uaWriteKey(uaID), func() error {
		var last error
		for try := 0; try < 2; try++ {
			if err := post(); err != nil {
				return err
			}
			if last = client.Eventually(ctx, landed); last == nil {
				return nil
			}
		}
		return fmt.Errorf("sigma accepted the assignment but it is not visible on user attribute %s: %w", uaID, last)
	})
}

// hasValue reports whether list has an entry for id with value val.
func hasValue[T any](list []T, match func(T) (id, val string), id, val string) bool {
	for _, a := range list {
		if gotID, gotVal := match(a); gotID == id && gotVal == val {
			return true
		}
	}
	return false
}
