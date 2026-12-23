package paths

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

const (
	maxDomain   = 253
	ipv6Literal = ".ipv6-literal.net" // how Windows writes an IPv6 address in a network path
	wslServer   = "wsl.localhost"
)

var (
	errHost = errors.New("the host name or address is not in a normal form")

	domainForm = regexp.MustCompile(`^[a-z0-9_-]{1,63}(?:\.[a-z0-9_-]{1,63})*$`)
	// Real sites break the strict rules for names: my_bucket.example.com, r3---sn-x.example.com.
	plainForm  = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	numberLast = regexp.MustCompile(`(?:^|\.)(?:[0-9]+|0x[0-9a-f]*)$`)
)

// Domain puts a host name or IP address in the fixed spelling.
func Domain(host string) (string, error) {
	if len(host) > maxDomain*utf8.UTFMax {
		return "", errHost
	}
	inner, bracket := strings.CutPrefix(host, "[")
	if bracket {
		inner, bracket = strings.CutSuffix(inner, "]")
		if address, err := netip.ParseAddr(inner); !bracket || err != nil || !address.Is6() {
			return "", errHost
		}
	}
	if address, err := netip.ParseAddr(inner); err == nil {
		if address.Zone() != "" {
			return "", errHost
		}
		return address.Unmap().String(), nil
	}
	name := strings.ToLower(host)
	if !plainForm.MatchString(host) || strings.Contains(name, "xn--") {
		var err error
		if name, err = idna.Lookup.ToASCII(host); err != nil {
			return "", errHost // its own text repeats the name
		}
	}
	name = strings.TrimSuffix(name, ".")
	if len(name) > maxDomain || !domainForm.MatchString(name) {
		return "", errHost
	}
	// Wide digits have become plain ones by now.
	if address, err := netip.ParseAddr(name); err == nil {
		return address.String(), nil
	}
	// Browsers and libc read these as an address: 2130706433, 0x7f.1.
	if numberLast.MatchString(name) {
		return "", errHost
	}
	return name, nil
}

// Trusted says whether a domain in the fixed spelling is on the trusted list.
func Trusted(list []string, domain string) bool {
	return domain != "" && slices.ContainsFunc(list, func(entry string) bool {
		base, below := strings.CutPrefix(entry, "*.")
		name, err := Domain(base)
		if err != nil {
			return false
		}
		if below {
			return strings.HasSuffix(domain, "."+name)
		}
		return domain == name
	})
}

// networkPlace reads server/share/rest. The drive shares of this machine are
// its own drives.
func networkPlace(p string) (place, error) {
	server, rest, _ := strings.Cut(p, "/")
	share, rest, _ := strings.Cut(rest, "/")
	shares, err := windowsParts(share)
	if err != nil || len(shares) != 1 || shares[0] == ".." {
		return place{}, errServer
	}
	share = lower(shares[0])
	server, own, err := serverName(server)
	if err != nil {
		return place{}, err
	}
	parts, err := windowsParts(rest)
	if err != nil {
		return place{}, err
	}
	if own {
		drive, ok := strings.CutSuffix(share, "$")
		if !ok || !isLetter(drive) {
			return place{}, errServer // a share by name hides which folder it is
		}
		return place{strings.ToUpper(drive) + ":", parts}, nil
	}
	// Linux on this machine sees the drives of Windows under /mnt.
	if server == wslServer && slices.Contains(parts, "mnt") {
		return place{}, errAmbiguous
	}
	return place{"//" + server + "/" + share, parts}, nil
}

// serverName gives a server its fixed spelling and says whether it is this machine.
func serverName(server string) (string, bool, error) {
	server = strings.ToLower(server)
	if server == "wsl$" || server == wslServer {
		return wslServer, false, nil
	}
	if literal, ok := strings.CutSuffix(strings.TrimSuffix(server, "."), ipv6Literal); ok {
		literal, _, _ = strings.Cut(literal, "s") // the network card
		server = "[" + strings.ReplaceAll(literal, "-", ":") + "]"
	}
	name, err := Domain(server)
	if err != nil {
		return "", false, err
	}
	if address, err := netip.ParseAddr(name); err == nil {
		own, err := ownAddress(address)
		if address.Is6() {
			name = strings.ReplaceAll(name, ":", "-") + ipv6Literal
		}
		return name, own, err
	}
	machine, err := os.Hostname()
	if err != nil {
		return "", false, fmt.Errorf("find the name of this machine: %w", err)
	}
	if machine, err = Domain(machine); err != nil {
		return "", false, err
	}
	short, _, _ := strings.Cut(machine, ".")
	netbios := short[:min(len(short), 15)]
	if name == "localhost" || name == machine || name == short || name == netbios {
		return name, true, nil
	}
	// It may be this machine with its domain, or another one with the same name.
	if first, _, _ := strings.Cut(name, "."); first == short || strings.HasSuffix(name, ".localhost") {
		return "", false, errServer
	}
	return name, false, nil
}

func ownAddress(address netip.Addr) (bool, error) {
	if address.IsLoopback() || address.IsUnspecified() {
		return true, nil
	}
	own, err := net.InterfaceAddrs()
	if err != nil {
		return false, fmt.Errorf("find the addresses of this machine: %w", err)
	}
	return slices.ContainsFunc(own, func(a net.Addr) bool {
		prefix, err := netip.ParsePrefix(a.String())
		return err == nil && prefix.Addr().Unmap().WithZone("") == address
	}), nil
}
