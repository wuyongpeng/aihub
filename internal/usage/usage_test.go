package usage

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCostUnknownIsNil(t *testing.T) {
	in := int64(1000)
	out := int64(500)
	got := Cost(&in, &out, 2, 8)
	if got == nil || *got != (1000*2+500*8)/1_000_000.0 {
		t.Fatal(got)
	}
	if Cost(nil, &out, 2, 8) != nil {
		t.Fatal("unknown tokens must not become zero cost")
	}
	total := Sum(&in, &out, nil)
	if total == nil || *total != 1500 {
		t.Fatal(total)
	}
	if Sum(nil, &out, nil) != nil {
		t.Fatal("partial usage")
	}
}

type memStore struct {
	rows []Record
	fail int
}

func (m *memStore) InsertUsage(ctx context.Context, rows []Record) error {
	if m.fail > 0 {
		m.fail--
		return errors.New("db down")
	}
	m.rows = append(m.rows, rows...)
	return nil
}

func TestBatchAndDrop(t *testing.T) {
	st := &memStore{}
	r := NewRecorder(st, 2, 10, time.Hour, nil)
	r.Enqueue(Record{RequestID: "a"})
	r.Enqueue(Record{RequestID: "b"})
	r.Enqueue(Record{RequestID: "c"})
	if r.Dropped() != 1 {
		t.Fatalf("dropped %d", r.Dropped())
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := r.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if len(st.rows) != 2 {
		t.Fatalf("rows %d", len(st.rows))
	}
}

func TestRetryThenDrop(t *testing.T) {
	st := &memStore{fail: 2}
	r := NewRecorder(st, 4, 1, time.Hour, nil)
	r.Enqueue(Record{RequestID: "z"})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := r.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if r.Dropped() == 0 || len(st.rows) != 0 {
		t.Fatalf("dropped=%d rows=%d", r.Dropped(), len(st.rows))
	}
}
