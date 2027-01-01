package hosts

import "testing"

func TestAPIFor(t *testing.T) {
	if got, err := APIFor("eu1"); got != "https://api-eu1.scanii.com" || err != nil {
		t.Errorf("got %s, %v", got, err)
	}
	for _, region := range []string{"", "local", "US1", "x.attacker.example/", "us1.scanii.com@attacker.example/", "us1\n"} {
		if got, err := APIFor(region); err == nil {
			t.Errorf("%q gives %s", region, got)
		}
	}
}
