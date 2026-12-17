package pty

import "testing"

func TestSearch(t *testing.T) {
	s := NewScreen(10, 4)
	defer s.Close()
	s.Write([]byte("hello world\r\nnothing\r\nHello   World\r\nhello world\r\n"))
	hits, more := s.Search("hello world", 5)
	if more || len(hits) != 1 {
		t.Fatalf("hits %+v more %v", hits, more)
	}
	if hits[0].Text != "hello world" {
		t.Errorf("text %q", hits[0].Text)
	}
	if _, more := s.Search("o", 0); !more {
		t.Error("a limit of none should say there's more")
	}
}
