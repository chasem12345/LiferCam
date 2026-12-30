package mqtt

import (
	"context"
	"time"
)

// Keeper holds a connection up: it connects, hands the connection to Session,
// and when that is over connects again, waiting longer each time it fails.
type Keeper struct {
	Options Options
	// Session uses one connection until it ends or ctx does. It publishes
	// everything afresh: nothing is carried over from the connection before.
	// When ctx ends it says its goodbyes itself; Keeper only disconnects.
	Session func(ctx context.Context, c *Client)
	// Failed is told why there is no connection. May be nil.
	Failed func(err error)

	// BackoffMin and BackoffMax bound the wait (5 s doubling to 60 s), and a
	// connection that lasted HealthyAfter (1 min) starts it over.
	BackoffMin, BackoffMax, HealthyAfter time.Duration
}

// Run keeps connecting until ctx ends.
func (k Keeper) Run(ctx context.Context) {
	if k.BackoffMin <= 0 {
		k.BackoffMin = 5 * time.Second
	}
	if k.BackoffMax < k.BackoffMin {
		k.BackoffMax = max(60*time.Second, k.BackoffMin)
	}
	if k.HealthyAfter <= 0 {
		k.HealthyAfter = time.Minute
	}
	wait := k.BackoffMin
	for ctx.Err() == nil {
		c, err := Dial(ctx, k.Options)
		if err == nil {
			up := time.Now()
			k.Session(ctx, c)
			if ctx.Err() != nil {
				c.Disconnect()
				return
			}
			if err = c.Err(); err == nil {
				err = ErrLost // the session gave up on a connection that is open
			}
			c.Close()
			if time.Since(up) >= k.HealthyAfter {
				wait = k.BackoffMin
			}
		}
		if ctx.Err() != nil {
			return
		}
		if k.Failed != nil {
			k.Failed(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, k.BackoffMax)
	}
}
