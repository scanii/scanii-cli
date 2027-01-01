// Package hosts names the only places the token of a sign-in may go.
package hosts

import (
	"fmt"
	"slices"
	"strings"
)

// A build for a test environment replaces these with -ldflags -X. Nothing
// that is read at run time can, and least of all a profile file.
var (
	Portal = "https://www.scanii.com"
	API    = "https://api-REGION.scanii.com"
)

// Regions are the ones that take a sign-in.
var Regions = []string{"us1", "eu1", "eu2", "ap1", "ap2", "ca1"}

// APIFor is the address of a region's API. A name that isn't in Regions is an
// error: it could make an address of any other place.
func APIFor(region string) (string, error) {
	if !slices.Contains(Regions, region) {
		return "", fmt.Errorf("there's no region %q", region)
	}
	return strings.ReplaceAll(API, "REGION", region), nil
}

// Name is an address without its scheme.
func Name(address string) string {
	_, name, _ := strings.Cut(address, "://")
	return name
}
