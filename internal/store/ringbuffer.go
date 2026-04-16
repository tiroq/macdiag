package store

// RingBuffer is a generic fixed-capacity circular buffer.
type RingBuffer[T any] struct {
	buf   []T
	head  int
	tail  int
	count int
	cap   int
}

// NewRingBuffer creates a RingBuffer with the given capacity.
// It panics if capacity is less than 1.
func NewRingBuffer[T any](capacity int) *RingBuffer[T] {
	if capacity < 1 {
		panic("ringbuffer: capacity must be >= 1")
	}
	return &RingBuffer[T]{
		buf: make([]T, capacity),
		cap: capacity,
	}
}

// Push adds an element, overwriting the oldest if full.
func (r *RingBuffer[T]) Push(v T) {
	r.buf[r.tail] = v
	r.tail = (r.tail + 1) % r.cap
	if r.count == r.cap {
		r.head = (r.head + 1) % r.cap
	} else {
		r.count++
	}
}

// All returns all elements in insertion order.
func (r *RingBuffer[T]) All() []T {
	out := make([]T, r.count)
	for i := 0; i < r.count; i++ {
		out[i] = r.buf[(r.head+i)%r.cap]
	}
	return out
}

// Len returns the number of elements currently stored.
func (r *RingBuffer[T]) Len() int { return r.count }

// Cap returns the capacity.
func (r *RingBuffer[T]) Cap() int { return r.cap }
