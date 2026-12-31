package profile

import (
	"testing"
	"time"
)

// A profile that is there again when its deletion gets to the selection stays
// selected: another sc has just told someone that it is the default.
func TestDeselectLeavesAProfileThatIsBack(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := save("work", &Profile{Endpoint: "localhost:1", Credentials: "k:s"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := setInUse("work"); err != nil {
		t.Fatal(err)
	}
	if was, err := deselect("work"); was || err != nil || !IsInUse("work") {
		t.Errorf("deselected: %t, %v", was, err)
	}
	if err := remove("work"); err != nil {
		t.Fatal(err)
	}
	if was, err := deselect("work"); !was || err != nil || !IsInUse(DefaultProfileName) {
		t.Errorf("deselected: %t, %v", was, err)
	}
}

// Deleting a profile that isn't in use doesn't wait for who has its lock.
func TestDeselectOfAnotherProfileDoesNotWait(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	lock, err := lockProfile("other", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	began := time.Now()
	if was, err := deselect("other"); was || err != nil {
		t.Errorf("deselected: %t, %v", was, err)
	}
	if took := time.Since(began); took > lockWait/2 {
		t.Errorf("took %s", took)
	}
}
