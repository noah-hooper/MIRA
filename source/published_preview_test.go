package main

import (
	"net/url"
	"testing"
)

func TestPublishedGuideBoundaries(t *testing.T) {
	for _, s := range guideSites {
		u, err := url.Parse(s)
		if err != nil || !publishedURL(u) {
			t.Fatalf("unreachable configured guide %s", s)
		}
	}
	for _, s := range []string{"https://jstoobysmith.github.io/Elsewhere/", "https://jstoobysmith.github.io/PhyslibVerso/%2e%2e/private", "https://localhost/PhyslibVerso/", "http://jstoobysmith.github.io/PhyslibVerso/", "https://jstoobysmith.github.io/PhyslibVerso/%5csecret", "https://example.com@jstoobysmith.github.io/PhyslibVerso/", "https://www.karlin.mff.cuni.cz/~krajicek/vddries.pdf/fake.html"} {
		u, _ := url.Parse(s)
		if publishedURL(u) {
			t.Fatalf("accepted %s", s)
		}
	}
}
