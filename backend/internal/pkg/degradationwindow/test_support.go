//go:build unit

package degradationwindow

import (
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func NewTestWindow(t *testing.T) *Window {
	t.Helper()
	fake := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: fake.Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	return New(rc)
}
