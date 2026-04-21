package session

import (
	"testing"
	"time"
)

func TestBindAndLookup(t *testing.T) {
	s := NewStore()
	s.Bind("sess-1", "gpt-4o", "dep-east", 30*time.Minute)

	depID, ok := s.Lookup("sess-1", "gpt-4o")
	if !ok {
		t.Fatal("expected lookup hit")
	}
	if depID != "dep-east" {
		t.Errorf("depID = %q, want dep-east", depID)
	}
}

func TestLookupMiss(t *testing.T) {
	s := NewStore()
	_, ok := s.Lookup("sess-1", "gpt-4o")
	if ok {
		t.Error("expected lookup miss for unknown session")
	}
}

func TestLookupExpired(t *testing.T) {
	s := NewStore()
	s.Bind("sess-1", "gpt-4o", "dep-east", 1*time.Millisecond)

	time.Sleep(5 * time.Millisecond)

	_, ok := s.Lookup("sess-1", "gpt-4o")
	if ok {
		t.Error("expected lookup miss for expired session")
	}
}

func TestCleanupRemovesExpired(t *testing.T) {
	s := NewStore()
	s.Bind("sess-1", "gpt-4o", "dep-east", 1*time.Millisecond)
	s.Bind("sess-2", "gpt-4o", "dep-west", 1*time.Hour)

	time.Sleep(5 * time.Millisecond)
	removed := s.Cleanup()

	if removed != 1 {
		t.Errorf("removed = %d, want 1", removed)
	}

	_, ok := s.Lookup("sess-2", "gpt-4o")
	if !ok {
		t.Error("expected sess-2 to survive cleanup")
	}
}
