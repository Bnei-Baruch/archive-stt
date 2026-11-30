package api

import (
	"crypto/subtle"
	"net"
	"net/http"
)

// mayStart is who starts a run, or it answers 401 / 403 and returns false. With keys set: a key, from anywhere.
// Without: only from this host (the script next to the service) -- reading goes through the proxy, starting a run
// does not. The peer address is the connection's own, never X-Forwarded-For: a header would let anyone claim to
// be local.
func (h *Handlers) mayStart(w http.ResponseWriter, r *http.Request) (string, bool) {
	who, code, msg := h.caller(r)
	if code != 0 {
		fail(w, code, msg)
		return "", false
	}
	return who, true
}

// trusted: the caller may start runs (a key, or this host); it also sees what is not public yet
func (h *Handlers) trusted(r *http.Request) bool {
	_, code, _ := h.caller(r)
	return code == 0
}

// caller is who calls with a key or from this host, else the status and message to answer
func (h *Handlers) caller(r *http.Request) (string, int, string) {
	if len(h.APIKeys) > 0 {
		key := r.Header.Get("X-API-Key")
		for name, k := range h.APIKeys {
			if key != "" && subtle.ConstantTimeCompare([]byte(key), []byte(k)) == 1 {
				return "key:" + name, 0, ""
			}
		}
		return "", http.StatusUnauthorized, "X-API-Key required"
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return "local", 0, ""
		}
	}
	return "", http.StatusForbidden, "runs are started from the service's own host"
}
