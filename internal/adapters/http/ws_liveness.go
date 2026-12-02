package httpapi

import (
	"context"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/igorzygin/go-chamber/internal/wire"
)

// StatusLagged closes an event socket whose subscriber missed events. The
// page reconnects on any close and reloads what it shows, which is the
// resync a stream with a hole needs.
const StatusLagged websocket.StatusCode = wire.StatusLagged

// eventsWriteTimeout bounds one frame's write to the event socket.
const eventsWriteTimeout = 15 * time.Second

// pingTiming is how often the event socket checks that the peer is still
// there (a half-open socket after a laptop sleeps or the network changes
// would otherwise look online forever) and how long a ping may go
// unanswered. Tests shorten it while other sockets may still read it.
var pingTiming = struct {
	sync.Mutex
	every, within time.Duration
}{every: 30 * time.Second, within: 15 * time.Second}

func pingEvery() (every, within time.Duration) {
	pingTiming.Lock()
	defer pingTiming.Unlock()
	return pingTiming.every, pingTiming.within
}

// writeEvent writes one JSON frame, giving up after eventsWriteTimeout;
// a write that times out closes the connection.
func writeEvent(ctx context.Context, c *websocket.Conn, v any) error {
	ctx, cancel := context.WithTimeout(ctx, eventsWriteTimeout)
	defer cancel()
	return wsjson.Write(ctx, c, v)
}

// keepAlive pings the peer every pingTiming.every until ctx ends, and
// calls gone when a ping goes unanswered. Pongs are read by the
// connection's reader, which must be running.
func keepAlive(ctx context.Context, c *websocket.Conn, gone func()) {
	every, within := pingEvery()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, within)
			err := c.Ping(pctx)
			cancel()
			if err != nil {
				gone()
				return
			}
		}
	}
}
