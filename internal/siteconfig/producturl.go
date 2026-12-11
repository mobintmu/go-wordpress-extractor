package siteconfig

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const MaxURLLength = 2048

// NormalizeProductURL checks that raw is an absolute http(s) URL with a host.
func NormalizeProductURL(raw string) (*url.URL, error) {
	invalid := errors.New("The url must be an absolute http or https URL.")
	raw = strings.TrimSpace(raw)
	if len(raw) > MaxURLLength {
		return nil, fmt.Errorf("The url must be at most %d characters.", MaxURLLength)
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Opaque != "" {
		return nil, invalid
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return nil, invalid
	}
	if u.User != nil {
		return nil, errors.New("The url must not contain user credentials.")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return nil, invalid
		}
	}
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	return u, nil
}
