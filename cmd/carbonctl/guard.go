package main

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// The API has no sign-in, and a browser on this machine reaches loopback for
// whatever page it has open. guarded keeps other pages out: a request must
// name a host that is carbonctl's (a page whose own name was pointed at this
// machine does not), and a browser's request must come from carbonctl's own
// page. Clients that are not browsers send no Origin and pass.
func guarded(allowedHosts []string, next http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		err := checkHost(request.Host, allowedHosts)
		if err == nil {
			err = protection.Check(asUnsafe(request))
		}
		if err != nil {
			slog.WarnContext(request.Context(), "refused a request", "reason", err.Error(),
				"host", request.Host, "origin", request.Header.Get("Origin"))
			http.Error(writer, err.Error(), http.StatusForbidden)
			return
		}
		next.ServeHTTP(writer, request)
	})
}

var errForeignHost = errors.New("carbonctl does not answer to this host name; serve takes others with --allowed-host")

// checkHost accepts loopback by name or address, and the configured names,
// each with any port.
func checkHost(hostport string, allowedHosts []string) error {
	host := (&url.URL{Host: hostport}).Hostname()
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	matches := func(allowed string) bool { return strings.EqualFold(host, allowed) }
	if matches("localhost") || slices.ContainsFunc(allowedHosts, matches) {
		return nil
	}
	return errForeignHost
}

// asUnsafe is the request as CrossOriginProtection is to judge it. That
// protection passes GET, HEAD and OPTIONS from anywhere, but here a read can
// turn the camera on, so those are judged as a POST is. A link followed from
// another site to a whole page is let through.
func asUnsafe(request *http.Request) *http.Request {
	isFollowedLink := request.Method == http.MethodGet &&
		request.Header.Get("Sec-Fetch-Mode") == "navigate" &&
		request.Header.Get("Sec-Fetch-Dest") == "document" &&
		request.Header.Get("Origin") == ""
	if isFollowedLink {
		return request
	}
	judged := request.Clone(request.Context())
	judged.Method = http.MethodPost
	return judged
}
