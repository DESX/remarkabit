package secure

import (
	"bytes"
	"testing"
)

func pair(t *testing.T, ck, sk Key) (*Session, *Session) {
	cn, _ := Nonce()
	sn, _ := Nonce()
	c, err := NewSession(ck, cn, sn, false)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSession(sk, cn, sn, true)
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

func TestRoundTripBothWays(t *testing.T) {
	k, _ := NewKey()
	c, s := pair(t, k, k)
	for i := 0; i < 3; i++ {
		got, err := s.Open(c.Seal([]byte("hello")))
		if err != nil || string(got) != "hello" {
			t.Fatalf("c->s %d: %q %v", i, got, err)
		}
		got, err = c.Open(s.Seal([]byte("back")))
		if err != nil || string(got) != "back" {
			t.Fatalf("s->c %d: %q %v", i, got, err)
		}
	}
}

func TestRejectsReplayReorderTamperWrongKey(t *testing.T) {
	k, _ := NewKey()
	c, s := pair(t, k, k)
	f0, f1 := c.Seal([]byte("a")), c.Seal([]byte("b"))
	if _, err := s.Open(f1); err == nil {
		t.Fatal("accepted out-of-order frame")
	}
	if _, err := s.Open(f0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(f0); err == nil {
		t.Fatal("accepted replayed frame")
	}
	bad := bytes.Clone(f1)
	bad[len(bad)-1] ^= 1
	if _, err := s.Open(bad); err == nil {
		t.Fatal("accepted tampered frame")
	}
	// A frame reflected back to its sender must not open (direction is in the nonce).
	c2, s2 := pair(t, k, k)
	if _, err := c2.Open(c2.Seal([]byte("x"))); err == nil {
		t.Fatal("accepted reflected frame")
	}
	_ = s2
	other, _ := NewKey()
	c3, s3 := pair(t, other, k)
	if _, err := s3.Open(c3.Seal([]byte("x"))); err == nil {
		t.Fatal("accepted frame under the wrong key")
	}
}

func TestSessionsDifferAcrossConnections(t *testing.T) {
	k, _ := NewKey()
	c1, _ := pair(t, k, k)
	_, s2 := pair(t, k, k)
	if _, err := s2.Open(c1.Seal([]byte("x"))); err == nil {
		t.Fatal("frame from another session accepted")
	}
}

func TestMatchToken(t *testing.T) {
	a, _ := NewKey()
	b, _ := NewKey()
	keys := []Key{a, b}
	if MatchToken(keys, b.AuthToken()) != 1 || MatchToken(keys, a.AuthToken()) != 0 {
		t.Fatal("token not matched")
	}
	for _, bad := range []string{"", "zz", a.Hex(), a.AuthToken()[:62]} {
		if MatchToken(keys, bad) != -1 {
			t.Fatalf("matched bad token %q", bad)
		}
	}
	if a.AuthToken() == a.Hex() || a.ID() == b.ID() {
		t.Fatal("derivations look wrong")
	}
}
