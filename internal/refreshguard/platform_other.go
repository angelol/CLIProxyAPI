//go:build !darwin

package refreshguard

import "context"

// Begin returns a release function covering exchange and credential persistence.
func Begin(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return func() {}, nil
}
