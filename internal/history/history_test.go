package history

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

/*
Scenario: Creating a new ring buffer with various capacities
Given capacity values (zero, positive)
When a ring buffer is created
Then it should not be nil and report correct capacity and zero count

Related spec scenarios: RS.MSC.31, RS.MSC.32
*/
func TestNewRingBuffer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		capacity int
		wantCap  int
	}{
		{"zero capacity", 0, 0},
		{"capacity 1", 1, 1},
		{"capacity 10", 10, 10},
		{"capacity 100", 100, 100},
	}

	for _, tt := range tests {
		tt := tt // capture range variable
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rb := NewRingBuffer(tt.capacity)
			require.NotNil(t, rb, "NewRingBuffer should not return nil")
			assert.Equal(t, tt.wantCap, rb.Capacity(), "Capacity() should match expected")
			assert.Zero(t, rb.Count(), "Count() should be zero for new buffer")
		})
	}
}

/*
Scenario: Adding records to ring buffer and retrieving all
Given a ring buffer with capacity 3
When records are added up to and beyond capacity
Then GetAll returns correct records, oldest records are overwritten on overflow

Related spec scenarios: RS.MSC.31, RS.MSC.32
*/
func TestRingBufferAddAndGetAll(t *testing.T) {
	t.Parallel()

	rb := NewRingBuffer(3)

	// Add first record
	record1 := RequestRecord{
		ID:        "1",
		Timestamp: time.Now(),
		Method:    "GET",
		Path:      "/test",
	}
	rb.Add(record1)

	records := rb.GetAll()
	require.Len(t, records, 1, "GetAll() should return 1 record")
	assert.Equal(t, "1", records[0].ID, "First record ID should be '1'")

	// Add second record
	record2 := RequestRecord{
		ID:        "2",
		Timestamp: time.Now(),
		Method:    "POST",
		Path:      "/test",
	}
	rb.Add(record2)

	records = rb.GetAll()
	require.Len(t, records, 2, "GetAll() should return 2 records")
	assert.Equal(t, "1", records[0].ID, "First record ID should be '1'")
	assert.Equal(t, "2", records[1].ID, "Second record ID should be '2'")

	// Fill buffer
	record3 := RequestRecord{ID: "3"}
	rb.Add(record3)

	records = rb.GetAll()
	require.Len(t, records, 3, "GetAll() should return 3 records")

	// Overflow buffer - should overwrite oldest
	record4 := RequestRecord{ID: "4"}
	rb.Add(record4)

	records = rb.GetAll()
	require.Len(t, records, 3, "GetAll() should return 3 records after overflow")
	// Should now contain records 2, 3, 4 (1 overwritten)
	assert.Equal(t, "2", records[0].ID, "After overflow, first record ID should be '2'")
	assert.Equal(t, "3", records[1].ID, "After overflow, second record ID should be '3'")
	assert.Equal(t, "4", records[2].ID, "After overflow, third record ID should be '4'")
}

/*
Scenario: Clearing all records from ring buffer
Given a ring buffer with several records
When Clear is called
Then count becomes zero and GetAll returns empty slice

Related spec scenarios: RS.MSC.31
*/
func TestRingBufferClear(t *testing.T) {
	t.Parallel()

	rb := NewRingBuffer(5)

	// Add some records
	for i := 0; i < 3; i++ {
		rb.Add(RequestRecord{ID: string(rune('0' + i))})
	}

	assert.Equal(t, 3, rb.Count(), "Count() should be 3 after adding records")

	rb.Clear()

	assert.Zero(t, rb.Count(), "Count() should be zero after Clear")

	records := rb.GetAll()
	assert.Empty(t, records, "GetAll() after Clear should return empty slice")
}

/*
Scenario: Zero‑capacity ring buffer behavior
Given a ring buffer with zero capacity
When records are added, retrieved, or cleared
Then operations are no‑ops, count stays zero, GetAll returns nil

Related spec scenarios: RS.MSC.32
*/
func TestRingBufferZeroCapacity(t *testing.T) {
	t.Parallel()

	rb := NewRingBuffer(0)

	// Adding to zero-capacity buffer should do nothing
	rb.Add(RequestRecord{ID: "test"})
	assert.Zero(t, rb.Count(), "Count() for zero-capacity buffer should be zero")
	assert.Zero(t, rb.Capacity(), "Capacity() should be zero")
	records := rb.GetAll()
	assert.Nil(t, records, "GetAll() for zero-capacity buffer should return nil")

	// Clear should not panic
	rb.Clear()
}

/*
Scenario: Concurrent access to ring buffer
Given a ring buffer with capacity 100
When one goroutine adds records while another reads concurrently
Then the buffer stays within capacity and no data races occur

Related spec scenarios: RS.MSC.31
*/
func TestRingBufferConcurrentAccess(t *testing.T) {
	t.Parallel()

	rb := NewRingBuffer(100)
	done := make(chan bool)

	// Start goroutine that adds records
	go func() {
		for i := 0; i < 1000; i++ {
			rb.Add(RequestRecord{ID: string(rune('A' + (i % 26)))})
		}
		done <- true
	}()

	// Concurrently read
	for i := 0; i < 100; i++ {
		records := rb.GetAll()
		_ = records
		time.Sleep(time.Microsecond)
	}

	<-done

	// Should have at most 100 records (capacity)
	assert.LessOrEqual(t, rb.Count(), 100, "Count() should be <= capacity")
}

/*
Scenario: Sequence numbers are monotonic and independent of timestamps
Given a ring buffer with capacity 3
When records sharing the same timestamp are added repeatedly
Then each record receives a unique, increasing Seq assigned under the write lock

Related spec scenarios: RS.MAPI.53, RS.MAPI.48
*/
func TestRingBufferAssignsMonotonicSequence(t *testing.T) {
	t.Parallel()

	rb := NewRingBuffer(3)
	sameTS := time.UnixMilli(1700000000000)

	var prev uint64
	for i := 0; i < 3; i++ {
		seq := rb.Add(RequestRecord{ID: string(rune('a' + i)), Timestamp: sameTS})
		require.Greater(t, seq, prev, "Seq must strictly increase")
		prev = seq
	}

	records := rb.GetAll()
	require.Len(t, records, 3)
	for i := 1; i < len(records); i++ {
		assert.Greater(t, records[i].Seq, records[i-1].Seq, "stored Seq must increase with commit order")
	}
}

/*
Scenario: Sequence numbers stay unique and increasing after overwrite
Given a ring buffer with capacity 2
When more records are added than the capacity
Then the retained records carry the newest sequences and sequences never repeat

Related spec scenarios: RS.MAPI.53, RS.MAPI.48
*/
func TestRingBufferSequenceAfterOverwrite(t *testing.T) {
	t.Parallel()

	rb := NewRingBuffer(2)
	for i := 0; i < 5; i++ {
		rb.Add(RequestRecord{ID: string(rune('0' + i))})
	}

	records := rb.GetAll()
	require.Len(t, records, 2)
	assert.Equal(t, "3", records[0].ID, "oldest retained record should be the third added")
	assert.Equal(t, "4", records[1].ID)
	assert.Less(t, records[0].Seq, records[1].Seq)
	assert.Equal(t, uint64(4), records[0].Seq, "overwrite must not reuse sequences")
	assert.Equal(t, uint64(5), records[1].Seq)
}

/*
Scenario: Clearing does not reuse sequence numbers
Given a ring buffer with records
When Clear is called and a new record is added
Then the new record's sequence continues from the pre-clear counter

Related spec scenarios: RS.MAPI.53, RS.MAPI.48
*/
func TestRingBufferClearKeepsSequenceMonotonic(t *testing.T) {
	t.Parallel()

	rb := NewRingBuffer(5)
	first := rb.Add(RequestRecord{ID: "1"})
	second := rb.Add(RequestRecord{ID: "2"})
	require.Equal(t, first+1, second)

	rb.Clear()
	third := rb.Add(RequestRecord{ID: "3"})
	assert.Greater(t, third, second, "Clear must not reset the sequence counter")
	assert.Equal(t, second+1, third)
}

/*
Scenario: Request record with response data
Given a request record containing a response
When fields are inspected
Then they contain expected values (ID, status code, duration, etc.)

Related spec scenarios: RS.MSC.31
*/
func TestRequestRecordWithResponse(t *testing.T) {
	t.Parallel()

	req := RequestRecord{
		ID:        "req1",
		Timestamp: time.Now(),
		Method:    "GET",
		Path:      "/users",
		Headers:   http.Header{"Content-Type": []string{"application/json"}},
		Body:      []byte(`{"test": true}`),
		Response: &ResponseRecord{
			StatusCode: 200,
			Headers:    http.Header{"X-Custom": []string{"value"}},
			Body:       []byte(`{"ok": true}`),
			Duration:   100 * time.Millisecond,
		},
	}

	// Basic sanity check
	assert.Equal(t, "req1", req.ID, "Request ID should be 'req1'")
	assert.Equal(t, 200, req.Response.StatusCode, "Response status code should be 200")
	assert.Equal(t, 100*time.Millisecond, req.Response.Duration, "Response duration should be 100ms")
}

/*
Scenario: Preassigned sparse sequences are preserved by the ring buffer
Given a ring buffer with capacity 5
When records with preassigned non-zero sequences and zero sequences are added
Then preserved sequences are retained and auto-assigned sequences never collide

Related spec scenarios: RS.MAPI.106, RS.MAPI.107
*/
func TestRingBufferPreservesPreassignedSequence(t *testing.T) {
	t.Parallel()

	rb := NewRingBuffer(5)
	preserved := rb.Add(RequestRecord{ID: "a", Seq: 10})
	auto := rb.Add(RequestRecord{ID: "b"})
	lower := rb.Add(RequestRecord{ID: "c", Seq: 2})
	next := rb.Add(RequestRecord{ID: "d"})

	assert.Equal(t, uint64(10), preserved)
	assert.Equal(t, uint64(11), auto, "auto sequence follows highest preserved sequence")
	assert.Equal(t, uint64(2), lower, "non-zero preassigned sequence is preserved")
	assert.Equal(t, uint64(12), next, "fallback counter never collides with preserved values")

	records := rb.GetAll()
	require.Len(t, records, 4)
	assert.Equal(t, []uint64{10, 11, 2, 12}, []uint64{records[0].Seq, records[1].Seq, records[2].Seq, records[3].Seq})
}

/*
Scenario: Sparse preassigned sequences remain unique after clear
Given a ring buffer with preserved and auto-assigned sequences
When Clear is called and more sparse/zero records are added
Then the global counter never resets or produces duplicate sequences

Related spec scenarios: RS.MAPI.106, RS.MAPI.108
*/
func TestRingBufferSparseSequenceAfterClear(t *testing.T) {
	t.Parallel()

	rb := NewRingBuffer(4)
	rb.Add(RequestRecord{ID: "a", Seq: 5})
	rb.Add(RequestRecord{ID: "b"})
	rb.Clear()

	sparse := rb.Add(RequestRecord{ID: "c", Seq: 20})
	auto := rb.Add(RequestRecord{ID: "d"})
	assert.Equal(t, uint64(20), sparse)
	assert.Equal(t, uint64(21), auto)

	records := rb.GetAll()
	require.Len(t, records, 2)
	assert.Equal(t, []uint64{20, 21}, []uint64{records[0].Seq, records[1].Seq})
}
