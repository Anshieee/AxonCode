package tui

import (
	"slices"
	"testing"
	"unsafe"
)

// Exercise both copy directions without opening or modifying the user's clipboard.
func TestClipboardMemoryRoundTrip(t *testing.T) {
	want := []uint16{'A', '中', 0xd83c, 0xdf33, 0}
	size := uintptr(len(want)) * unsafe.Sizeof(want[0])
	h, _, err := procGlobalAlloc.Call(gmemMoveable, size)
	if h == 0 {
		t.Fatal(err)
	}
	defer procGlobalFree.Call(h)
	ptr, _, err := procGlobalLock.Call(h)
	if ptr == 0 {
		t.Fatal(err)
	}
	defer procGlobalUnlock.Call(h)
	got := make([]uint16, len(want))
	procMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&want[0])), size)
	procMoveMemory.Call(uintptr(unsafe.Pointer(&got[0])), ptr, size)
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
