//go:build unit

package repository

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestValueAdmission(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	c := NewConcurrencyCache(client, 10, 10).(*concurrencyCache)
	ctx := context.Background()
	mr.Set(service.ValueLeaseKey(7), "owner")
	ok, e := c.AcquireAccountSlot(ctx, 7, 3, "one")
	require.NoError(t, e)
	require.False(t, ok)
	ok, e = c.AcquireLiveLease(ctx, 7, 3, 5, 3, 6, "live", false)
	require.NoError(t, e)
	require.False(t, ok)
	ok, e = c.AcquireAccountSlot(ctx, 8, 3, "other")
	require.NoError(t, e)
	require.True(t, ok)
	mr.Del(service.ValueLeaseKey(7))
	ok, e = c.AcquireAccountSlot(ctx, 7, 3, "one")
	require.NoError(t, e)
	require.True(t, ok)
}
