// Package degradationwindow retains only anonymized upstream error events.
// Gateway requests never wait for Redis; a background writer batches the events.
package degradationwindow

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const key = "ops:degradation:window:v1"

type Event struct {
	At             int64
	Account, Group int64
	Code           int
}

type Window struct{ client *redis.Client }

func New(client *redis.Client) *Window { return &Window{client: client} }
func (w *Window) Add(ctx context.Context, events []Event) error {
	zs := make([]redis.Z, 0, len(events))
	for _, ev := range events {
		raw, _ := json.Marshal(ev)
		zs = append(zs, redis.Z{Score: float64(ev.At), Member: uuid.NewString() + string(raw)})
	}
	_, err := w.client.Pipelined(ctx, func(p redis.Pipeliner) error {
		p.ZAdd(ctx, key, zs...)
		p.Expire(ctx, key, 65*time.Minute)
		return nil
	})
	return err
}

func (w *Window) Read(ctx context.Context, since int64) ([]Event, error) {
	minScore := strconv.FormatInt(since, 10)
	if err := w.client.ZRemRangeByScore(ctx, key, "-inf", "("+minScore).Err(); err != nil {
		return nil, err
	}
	values, err := w.client.ZRangeByScore(ctx, key, &redis.ZRangeBy{Min: minScore, Max: "+inf"}).Result()
	if err != nil {
		return nil, err
	}
	out := make([]Event, 0, len(values))
	for _, raw := range values {
		var ev Event
		if len(raw) > 36 && json.Unmarshal([]byte(raw[36:]), &ev) == nil {
			out = append(out, ev)
		}
	}
	return out, nil
}
