//go:build darwin && !cgo

package refreshguard

import (
	"context"
	"sync"

	log "github.com/sirupsen/logrus"
)

var warnNoCGO sync.Once

// Non-cgo builds preserve existing refresh behavior, but explicitly report the
// missing platform protection. Production macOS releases must build with cgo.
func Begin(ctx context.Context) (func(), error) {
	warnNoCGO.Do(func() { log.Warn("macOS token refresh sleep protection is unavailable: rebuild with CGO_ENABLED=1") })
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return func() {}, nil
}
