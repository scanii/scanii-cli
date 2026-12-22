package profile

import (
	"slices"
	"testing"
)

func TestShortKey(t *testing.T) {
	for key, want := range map[string]string{
		"":                                 "",
		"key":                              "key",
		"123456789012":                     "123456789012",
		"1234567890123":                    "1234…0123",
		"7c1e0a5b9f3d4e62a8b7c6d5e4f3d264": "7c1e…d264",
		"sck_123456789012":                 "sck_123456789012",
		"sck_ExampleExamplex9Tz":           "sck_Exam…x9Tz",
		"ñandúñandúñandú":                  "ñand…andú",
	} {
		if got := shortKey(key); got != want {
			t.Errorf("shortKey(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestCompareNames(t *testing.T) {
	var got []string
	list := []named{{name: "local-2"}, {name: "proxy"}, {name: "ap1"}, {name: "default"}, {name: "local"}}
	slices.SortFunc(list, compareNames)
	for _, p := range list {
		got = append(got, p.name)
	}
	if want := []string{"default", "ap1", "local", "local-2", "proxy"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
