package config

import (
	"errors"
	"net/netip"
	"strings"
)

// ParseProxyFrom reads the proxyFrom setting: the one IP address of the machine
// whose requests may serve the page under a path prefix (Home Assistant's, for
// the LiferCam Proxy app). "" is none, the zero address.
func ParseProxyFrom(s string) (netip.Addr, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Addr{}, nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" || a.IsUnspecified() || a.IsMulticast() {
		return netip.Addr{}, errors.New("The address of the Home Assistant machine must be one IP address, such as 192.168.1.5.")
	}
	return a.Unmap(), nil
}
