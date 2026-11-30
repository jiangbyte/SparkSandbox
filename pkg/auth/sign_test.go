package auth

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestBuildCanonicalAndSign(t *testing.T) {
	bodyHash := BodySHA256Hex([]byte(`{"a":1}`))
	emptyHash := BodySHA256Hex(nil)
	if emptyHash != BodySHA256Hex([]byte{}) {
		t.Fatal("nil body 与空串哈希应一致")
	}
	canon := BuildCanonical("demo", "1700000000", "nonce-abcdefgh", bodyHash)
	expect := fmt.Sprintf("access_key=demo&body_sha256=%s&nonce=nonce-abcdefgh&timestamp=1700000000", bodyHash)
	if canon != expect {
		t.Fatalf("canonical mismatch:\n got %s\nwant %s", canon, expect)
	}
	sig := Sign("secret", canon)
	if len(sig) != 64 {
		t.Fatalf("sign len=%d", len(sig))
	}
	if Sign("secret", canon) != sig {
		t.Fatal("Sign 应确定性")
	}
	if Sign("other", canon) == sig {
		t.Fatal("不同 secret 不应同签")
	}
}

func TestVerifyOKAndFailures(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	body := []byte(`{"x":1}`)
	cred := Credentials{
		AccessKey: "demo",
		Timestamp: "1700000000",
		Nonce:     "nonce-abcdefgh",
		Sign: Sign("secret", BuildCanonical("demo", "1700000000", "nonce-abcdefgh", BodySHA256Hex(body))),
	}
	ok := Verify(VerifyInput{Cred: cred, Body: body, Secret: "secret", Now: now, Skew: 5 * time.Minute})
	if !ok.OK {
		t.Fatalf("expect ok, got %s", ok.Reason)
	}

	bad := cred
	bad.Sign = "00"
	if res := Verify(VerifyInput{Cred: bad, Body: body, Secret: "secret", Now: now, Skew: time.Minute}); res.OK || res.Reason != "bad_sign" {
		t.Fatalf("bad_sign: %+v", res)
	}

	skewed := cred
	skewed.Timestamp = "1"
	skewed.Sign = Sign("secret", BuildCanonical(skewed.AccessKey, skewed.Timestamp, skewed.Nonce, BodySHA256Hex(body)))
	if res := Verify(VerifyInput{Cred: skewed, Body: body, Secret: "secret", Now: now, Skew: time.Minute}); res.OK || res.Reason != "skew" {
		t.Fatalf("skew: %+v", res)
	}

	if res := Verify(VerifyInput{Cred: Credentials{}, Body: nil, Secret: "secret", Now: now}); res.Reason != "missing" {
		t.Fatalf("missing: %+v", res)
	}
	if res := Verify(VerifyInput{Cred: cred, Body: body, Secret: "", Now: now, Skew: time.Minute}); res.Reason != "unknown_key" {
		t.Fatalf("unknown_key: %+v", res)
	}
	if res := Verify(VerifyInput{Cred: cred, Body: body, Secret: "secret", Now: now, RejectBearer: true}); res.Reason != "bearer_forbidden" {
		t.Fatalf("bearer: %+v", res)
	}
}

func TestVerifierReplayAndRace(t *testing.T) {
	keys := &AtomicKeys{}
	keys.Store(NewKeyTable(map[string]string{"demo": "secret"}))
	v := &Verifier{Keys: keys, Nonces: NewNonceStore(time.Minute, 1000), Skew: 5 * time.Minute}
	now := time.Now()
	ts := fmt.Sprintf("%d", now.Unix())
	body := []byte(`{}`)
	makeCred := func(nonce string) Credentials {
		return Credentials{
			AccessKey: "demo",
			Timestamp: ts,
			Nonce:     nonce,
			Sign:      Sign("secret", BuildCanonical("demo", ts, nonce, BodySHA256Hex(body))),
		}
	}
	c1 := makeCred("nonce-aaaaaaaa")
	if res := v.Check(c1, body, false, now); !res.OK {
		t.Fatalf("first: %s", res.Reason)
	}
	if res := v.Check(c1, body, false, now); res.OK || res.Reason != "replay" {
		t.Fatalf("replay: %+v", res)
	}

	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := makeCred(fmt.Sprintf("nonce-parallel-%04d", i))
			if res := v.Check(c, body, false, now); !res.OK {
				errs <- res.Reason
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for r := range errs {
		t.Fatalf("parallel verify failed: %s", r)
	}
}

func TestKeyTableLookupAndEnv(t *testing.T) {
	tbl := NewKeyTable(map[string]string{" a ": " s ", "": "x", "b": ""})
	if _, ok := tbl.Lookup("a"); !ok {
		t.Fatal("trimmed id")
	}
	if tbl.Len() != 1 {
		t.Fatalf("len=%d", tbl.Len())
	}
	ak := &AtomicKeys{}
	ak.Store(tbl)
	if s, ok := ak.Lookup("a"); !ok || s != "s" {
		t.Fatalf("atomic lookup %q %v", s, ok)
	}
	m := ParseAccessKeysEnv("demo:change-me, other:sec2, bad")
	if m["demo"] != "change-me" || m["other"] != "sec2" || len(m) != 2 {
		t.Fatalf("%v", m)
	}
}

func TestNonceCapacity(t *testing.T) {
	s := NewNonceStore(time.Minute, 2)
	now := time.Now()
	if !s.See("k", "n1-aaaaaa", now) || !s.See("k", "n2-aaaaaa", now) {
		t.Fatal("first two should pass")
	}
	if s.See("k", "n3-aaaaaa", now) {
		t.Fatal("capacity full should reject")
	}
}

func TestPrecheck(t *testing.T) {
	keys := &AtomicKeys{}
	keys.Store(NewKeyTable(map[string]string{"demo": "secret"}))
	v := &Verifier{Keys: keys, Skew: time.Minute}
	now := time.Now()
	cred := Credentials{AccessKey: "demo", Timestamp: fmt.Sprintf("%d", now.Unix()), Nonce: "nonce-abcdefgh", Sign: "deadbeef"}
	if res := v.Precheck(cred, now); !res.OK {
		t.Fatalf("precheck: %s", res.Reason)
	}
	cred.AccessKey = "nope"
	if res := v.Precheck(cred, now); res.Reason != "unknown_key" {
		t.Fatalf("want unknown_key got %s", res.Reason)
	}
}
