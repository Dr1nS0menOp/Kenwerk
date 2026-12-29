// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kenwerk/kenwerk/internal/jsonfault"
	"github.com/kenwerk/kenwerk/internal/webui"
)

// CSPReportPath is where browsers send what the Content Security Policy of the app blocked
// (SEC-255, ASVS 3.4.7). The policy, which webui writes, names it.
const CSPReportPath = webui.CSPReportPath

// What a browser may send, and how often. A page that breaks its policy sends a report for
// every blocked load, so a few dozen a minute per address is generous; the limit for all
// addresses together keeps a flood out of the log.
const (
	maxCSPReportBytes        = 16 << 10
	cspReportsPerAddress     = 60
	cspReportsPerInstance    = 600
	cspReportWindow          = time.Minute
	cspReportInstanceKey     = "all"
	maxReportedCSPFieldRunes = 200
)

func (s *Server) registerCSPRoutes() {
	// Public: a browser sends a report without a session, often from a page whose script was
	// blocked. The route changes nothing and only writes a line to the log; its body and how
	// often an address may send are limited.
	s.router.HandleFunc("POST "+CSPReportPath, Public, s.handleCSPReport)
}

// cspViolation is what the log keeps of one report: the directive, and where the blocked
// thing and the page came from, without a path or query that could hold a token.
type cspViolation struct {
	Directive string
	Blocked   string
	Page      string
}

// legacyCSPReport is the body of report-uri (application/csp-report), which the policy no longer
// names; a browser that still uses it, or a policy an operator's proxy adds, may send one.
type legacyCSPReport struct {
	Report struct {
		DocumentURI        string `json:"document-uri"`
		ViolatedDirective  string `json:"violated-directive"`
		EffectiveDirective string `json:"effective-directive"`
		BlockedURI         string `json:"blocked-uri"`
	} `json:"csp-report"`
}

// reportingAPIReport is one report of report-to (application/reports+json).
type reportingAPIReport struct {
	Type string `json:"type"`
	Body struct {
		DocumentURL        string `json:"documentURL"`
		EffectiveDirective string `json:"effectiveDirective"`
		BlockedURL         string `json:"blockedURL"`
	} `json:"body"`
}

func (s *Server) handleCSPReport(w http.ResponseWriter, r *http.Request) {
	if !s.cspReportsByAddress.allow(addressKey(metaFrom(r).IP)) || !s.cspReportsAll.allow(cspReportInstanceKey) {
		w.Header().Set("Retry-After", strconv.Itoa(int(cspReportWindow.Seconds())))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many requests. Try again later.")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCSPReportBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "The report is too large.")
		return
	}
	if err != nil {
		badBody(w, err)
		return
	}
	violations, ok := parseCSPReports(body)
	if !ok {
		badBody(w, jsonfault.Unreadable())
		return
	}
	for _, v := range violations {
		s.deps.Log.Warn("content security policy violation", "directive", v.Directive, "blocked", v.Blocked,
			"page", v.Page, "request_id", RequestIDFrom(r.Context()))
	}
	w.WriteHeader(http.StatusNoContent)
}

// parseCSPReports reads either form of report. ok is false for a body that is neither.
func parseCSPReports(body []byte) ([]cspViolation, bool) {
	var legacy legacyCSPReport
	if err := json.Unmarshal(body, &legacy); err == nil && legacy.Report.DocumentURI != "" {
		directive := legacy.Report.EffectiveDirective
		if directive == "" {
			directive = legacy.Report.ViolatedDirective
		}
		return []cspViolation{{Directive: shortField(directive), Blocked: originOnly(legacy.Report.BlockedURI),
			Page: pathOnly(legacy.Report.DocumentURI)}}, true
	}
	var reports []reportingAPIReport
	if err := json.Unmarshal(body, &reports); err != nil {
		return nil, false
	}
	var out []cspViolation
	for _, rep := range reports {
		if rep.Type != "csp-violation" {
			continue
		}
		out = append(out, cspViolation{Directive: shortField(rep.Body.EffectiveDirective),
			Blocked: originOnly(rep.Body.BlockedURL), Page: pathOnly(rep.Body.DocumentURL)})
	}
	return out, true
}

// originOnly keeps the scheme and host of a blocked address, or a keyword such as inline or
// eval, which is all a reader needs to find the cause.
func originOnly(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return shortField(raw)
	}
	if u.Host == "" {
		return shortField(u.Scheme)
	}
	return shortField(u.Scheme + "://" + u.Host)
}

// pathOnly keeps the path of the page, without its query or fragment.
func pathOnly(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return shortField(u.Path)
}

// shortField cuts a field of a report to a length a log line can hold, without line breaks: the
// log is JSON, which escapes them anyway, but a field never needs one.
func shortField(s string) string {
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ToValidUTF8(s, "")
	if r := []rune(s); len(r) > maxReportedCSPFieldRunes {
		return string(r[:maxReportedCSPFieldRunes])
	}
	return s
}
