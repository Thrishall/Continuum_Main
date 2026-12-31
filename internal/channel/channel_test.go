package channel

import "testing"

func TestMockFailsThenAcceptsARepeat(t *testing.T) {
	m := Mock{FailEvery: 2}
	if m.Send("a", "", "") != nil || m.Send("b", "", "") == nil {
		t.Fatal("expected the second new key to fail")
	}
	if m.Send("b", "", "") != nil || m.Send("a", "", "") != nil {
		t.Fatal("a retry or a repeated key was refused")
	}
}
