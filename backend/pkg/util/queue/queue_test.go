// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package queue

import (
	"testing"
)

type testQueueObject struct {
	name string
	val  int
}

func testQueueKeyFunc(obj any) string {
	return obj.(testQueueObject).name
}

func compareQueueInts(a, b any) bool {
	return a.(testQueueObject).val < b.(testQueueObject).val
}

func TestQueuePushOrUpdateAndPopOrder(t *testing.T) {
	h := New(testQueueKeyFunc, compareQueueInts)
	h.PushOrUpdate(testQueueObject{name: "foo", val: 10})
	h.PushOrUpdate(testQueueObject{name: "bar", val: 1})
	h.PushOrUpdate(testQueueObject{name: "baz", val: 11})
	h.PushOrUpdate(testQueueObject{name: "zab", val: 30})
	h.PushOrUpdate(testQueueObject{name: "foo", val: 13}) // updates existing key in place

	if h.Len() != 4 {
		t.Fatalf("expected length 4, got %d", h.Len())
	}

	// Reorder sorts ascending by lessFunc and Pop removes from the tail,
	// so elements pop in descending order of val.
	h.Reorder()
	wantOrder := []int{30, 13, 11, 1}
	for _, want := range wantOrder {
		got := h.Pop().(testQueueObject).val
		if got != want {
			t.Fatalf("expected %d, got %d", want, got)
		}
	}
	if h.Len() != 0 {
		t.Fatalf("expected empty queue, got %d", h.Len())
	}
}

func TestQueuePushIfNotPresent(t *testing.T) {
	h := New(testQueueKeyFunc, compareQueueInts)
	if !h.PushIfNotPresent(testQueueObject{name: "foo", val: 10}) {
		t.Fatal("expected initial PushIfNotPresent to return true")
	}
	if !h.PushIfNotPresent(testQueueObject{name: "bar", val: 1}) {
		t.Fatal("expected second distinct PushIfNotPresent to return true")
	}
	if h.PushIfNotPresent(testQueueObject{name: "foo", val: 99}) {
		t.Fatal("expected duplicate PushIfNotPresent to return false")
	}

	if h.Len() != 2 {
		t.Fatalf("expected length 2, got %d", h.Len())
	}
	got := h.GetByKey("foo").(testQueueObject).val
	if got != 10 {
		t.Fatalf("expected original foo val 10 to remain unchanged, got %d", got)
	}
}

func TestQueueDeleteAndDeleteByKey(t *testing.T) {
	h := New(testQueueKeyFunc, compareQueueInts)
	foo := testQueueObject{name: "foo", val: 10}
	bar := testQueueObject{name: "bar", val: 1}
	baz := testQueueObject{name: "baz", val: 11}
	h.PushOrUpdate(foo)
	h.PushOrUpdate(bar)
	h.PushOrUpdate(baz)

	if removed := h.Delete(bar); removed == nil || removed.(testQueueObject).name != "bar" {
		t.Fatalf("expected Delete(bar) to return bar, got %#v", removed)
	}
	if removed := h.DeleteByKey("baz"); removed == nil || removed.(testQueueObject).name != "baz" {
		t.Fatalf("expected DeleteByKey(baz) to return baz, got %#v", removed)
	}
	if missing := h.DeleteByKey("non-existent"); missing != nil {
		t.Fatalf("expected nil for missing key, got %#v", missing)
	}

	if h.Len() != 1 {
		t.Fatalf("expected length 1, got %d", h.Len())
	}
	if got := h.Pop().(testQueueObject).name; got != "foo" {
		t.Fatalf("expected remaining item foo, got %s", got)
	}
}

func TestQueueGetListAndReorderWithFunc(t *testing.T) {
	h := New(testQueueKeyFunc, compareQueueInts)
	if len(h.List()) != 0 {
		t.Fatalf("expected empty list initially, got %d", len(h.List()))
	}

	h.PushOrUpdate(testQueueObject{name: "a", val: 5})
	h.PushOrUpdate(testQueueObject{name: "b", val: 2})
	h.PushOrUpdate(testQueueObject{name: "c", val: 9})

	if got := h.Get(testQueueObject{name: "b"}); got == nil || got.(testQueueObject).val != 2 {
		t.Fatalf("expected Get(b) val 2, got %#v", got)
	}
	if got := h.Get(testQueueObject{name: "missing"}); got != nil {
		t.Fatalf("expected nil for missing object, got %#v", got)
	}
	if got := h.GetByKey("c"); got == nil || got.(testQueueObject).val != 9 {
		t.Fatalf("expected GetByKey(c) val 9, got %#v", got)
	}
	if len(h.List()) != 3 {
		t.Fatalf("expected 3 items from List, got %d", len(h.List()))
	}

	// Reorder descending so Pop returns the smallest value first.
	h.ReorderWithFunc(func(a, b any) bool {
		return a.(testQueueObject).val > b.(testQueueObject).val
	})
	if got := h.Pop().(testQueueObject).val; got != 2 {
		t.Fatalf("expected smallest item 2 after descending reorder, got %d", got)
	}
	if got := h.Top().(testQueueObject).val; got != 5 {
		t.Fatalf("expected next tail item 5 from Top, got %d", got)
	}
}
