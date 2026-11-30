package main

// IPv6: every device has its own public address, so there is nothing to detect from outside and nothing to
// forward. The interface shows this PC's global IPv6 addresses; a caller with IPv6 calls one of them directly
// (the router's firewall must let the UDP port in). Windows keeps a stable address and temporary ones that
// change daily; only the stable one is fit to give to callers.

import (
	"sort"
	"unsafe"

	"golang.org/x/sys/windows"
)

type IPv6Addr struct {
	IP        string `json:"ip"`
	Adapter   string `json:"adapter"`
	Temporary bool   `json:"temporary"` // random suffix that Windows replaces regularly (privacy address)
}

// ipSuffixOriginRandom: NL_SUFFIX_ORIGIN IpSuffixOriginRandom, the mark of a temporary address.
const ipSuffixOriginRandom = 4

// ipDadStatePreferred: NL_DAD_STATE IpDadStatePreferred, an address in use (not deprecated or tentative).
const ipDadStatePreferred = 4

// globalIPv6 lists the public IPv6 addresses of adapters that are up: no link-local (fe80::), no local network
// addresses (fc00::/7), no loopback. Stable addresses first.
func globalIPv6() []IPv6Addr {
	size := uint32(15000)
	var buf []byte
	for i := 0; i < 3; i++ {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_INET6,
			windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST|windows.GAA_FLAG_SKIP_DNS_SERVER,
			0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil
		}
		buf = nil
	}
	if buf == nil {
		return nil
	}
	var out []IPv6Addr
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		if a.OperStatus != windows.IfOperStatusUp || a.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
			continue
		}
		name := windows.UTF16PtrToString(a.FriendlyName)
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			ip := u.Address.IP()
			if ip == nil || ip.To4() != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || u.DadState != ipDadStatePreferred {
				continue
			}
			out = append(out, IPv6Addr{IP: ip.String(), Adapter: name, Temporary: u.SuffixOrigin == ipSuffixOriginRandom})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return !out[i].Temporary && out[j].Temporary })
	return out
}
