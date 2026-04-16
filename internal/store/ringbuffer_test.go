package store_test

import (
	"testing"

	"github.com/tiroq/macdiag/internal/store"
)

func TestRingBufferBasic(t *testing.T) {
	rb := store.NewRingBuffer[int](3)

	if rb.Len() != 0 {
		t.Errorf("Len: got %d, want 0", rb.Len())
	}
	if rb.Cap() != 3 {
		t.Errorf("Cap: got %d, want 3", rb.Cap())
	}

	rb.Push(1)
	rb.Push(2)
	rb.Push(3)

	if rb.Len() != 3 {
		t.Errorf("Len: got %d, want 3", rb.Len())
	}

	all := rb.All()
	if len(all) != 3 || all[0] != 1 || all[1] != 2 || all[2] != 3 {
		t.Errorf("All: got %v, want [1 2 3]", all)
	}
}

func TestRingBufferOverwrite(t *testing.T) {
	rb := store.NewRingBuffer[int](3)
	rb.Push(1)
	rb.Push(2)
	rb.Push(3)
	rb.Push(4) // overwrites 1

	all := rb.All()
	if len(all) != 3 || all[0] != 2 || all[1] != 3 || all[2] != 4 {
		t.Errorf("All: got %v, want [2 3 4]", all)
	}
}

func TestRingBufferEmpty(t *testing.T) {
	rb := store.NewRingBuffer[string](5)
	all := rb.All()
	if len(all) != 0 {
		t.Errorf("expected empty slice, got %v", all)
	}
}
