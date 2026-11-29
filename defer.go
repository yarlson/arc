package arc

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
)

type deferMarker interface {
	deferValueType() reflect.Type
}

// Defer represents an asynchronous value resolved in a goroutine and streamed
// to the client as a Promise<T>.
type Defer[T any] struct {
	id int64
}

func (Defer[T]) deferValueType() reflect.Type {
	return reflect.TypeFor[T]()
}

// MarshalJSON encodes the deferred reference placeholder consumed by the client runtime.
func (d Defer[T]) MarshalJSON() ([]byte, error) {
	return fmt.Appendf(nil, `{"$defer":%d}`, d.id), nil
}

type deferFrame struct {
	Kind  string `json:"kind"`
	ID    int64  `json:"id"`
	OK    bool   `json:"ok"`
	Value any    `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
}

type streamKey struct{}

type deferStream struct {
	ctx    context.Context
	cancel context.CancelFunc
	nextID atomic.Int64
	frames chan deferFrame
	wg     sync.WaitGroup
}

func newDeferStream(parent context.Context) (*deferStream, context.Context) {
	cctx, cancel := context.WithCancel(parent)
	s := &deferStream{
		cancel: cancel,
		frames: make(chan deferFrame, 16),
	}
	// Store the stream-bearing context on s so nested Async calls inherit it.
	s.ctx = context.WithValue(cctx, streamKey{}, s)
	return s, s.ctx
}

// Async schedules fn on a request-scoped goroutine and returns a Defer[T]
// handle that serializes as {"$defer": id} and streams its resolution.
func Async[T any](ctx context.Context, fn func(context.Context) (T, error)) Defer[T] {
	s, ok := ctx.Value(streamKey{}).(*deferStream)
	if !ok {
		panic("arc.Async called outside an arc loader context")
	}
	id := s.nextID.Add(1)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		var (
			val T
			err error
		)
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("panic in deferred loader %d: %v", id, r)
				}
			}()
			val, err = fn(s.ctx)
		}()

		frame := deferFrame{Kind: "defer", ID: id, OK: err == nil}
		if err != nil {
			frame.Error = "deferred load failed"
		} else {
			frame.Value = val
		}

		select {
		case s.frames <- frame:
		case <-s.ctx.Done():
		}
	}()
	return Defer[T]{id: id}
}

func (s *deferStream) closeWhenDone() {
	go func() {
		s.wg.Wait()
		close(s.frames)
	}()
}

func (s *deferStream) abort() {
	s.cancel()
	s.wg.Wait()
}
