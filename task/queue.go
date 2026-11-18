package task

// queue is a FIFO backed by a growable ring buffer.
//
// It is not safe for concurrent use: the pool guards every access with its
// mutex, which is why Len and the ring indices can stay plain integers.
type queue[T any] struct {
	items []T
	head  int
	size  int
}

// newQueue returns an empty queue; the backing array grows on demand.
func newQueue[T any]() *queue[T] {
	return &queue[T]{}
}

// len returns the number of buffered elements.
func (q *queue[T]) len() int {
	return q.size
}

// push appends v to the back of the queue.
func (q *queue[T]) push(v T) {
	if q.size == len(q.items) {
		q.grow()
	}
	q.items[(q.head+q.size)%len(q.items)] = v
	q.size++
}

// pop removes and returns the front element, reporting whether one was present.
func (q *queue[T]) pop() (v T, ok bool) {
	if q.size == 0 {
		return v, false
	}

	var zero T
	v = q.items[q.head]
	// Drop the reference so a finished submission can be garbage collected.
	q.items[q.head] = zero
	q.head = (q.head + 1) % len(q.items)
	q.size--

	if q.size == 0 {
		q.head = 0
	}

	return v, true
}

// grow doubles the ring, copying the buffered elements into a linear layout.
func (q *queue[T]) grow() {
	capacity := max(2*len(q.items), 8)

	items := make([]T, capacity)
	for i := range q.size {
		items[i] = q.items[(q.head+i)%len(q.items)]
	}

	q.items, q.head = items, 0
}
