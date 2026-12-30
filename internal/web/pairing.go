// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"crypto/x509"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/enbility/ship-go/cert"

	"github.com/SukramJ/go-bridgeui"

	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
)

// assetsFS holds the pairing and the commissioning page: hand-written HTML, JS and CSS, no
// build step, every URL relative so it works behind Ingress
// (go-bridgeui: server.go:29-33). No inline script or handler: the CSP is
// default-src 'self' (server.go:295).
//
//go:embed assets
var assetsFS embed.FS

// IngressProxy is the Supervisor's address on the hassio network, from which
// the Ingress proxy reaches an add-on (supervisor:
// supervisor/docker/network.py:188-190; go-ha2fabric:
// internal/config/config.go). That the proxied requests leave from it is
// inferred from the Supervisor being the proxy, not observed.
const IngressProxy = "172.30.32.2"

// maxBody caps a pairing request body; an import carries two PEM blocks.
const maxBody = 64 << 10

// pairing serves the pairing page and its API.
type pairing struct {
	d *Deps
	access
}

// access says who may act: without WEB_USER only this host and Home
// Assistant Ingress. The commissioning page and the dashboard's write
// (server.go) take it over.
type access struct {
	// authOn mirrors go-bridgeui's condition for Basic auth on the whole
	// mux (server.go:194-212): then every request reaching a route is
	// authenticated.
	authOn bool
}

// register adds the pairing page and its routes to the dashboard's mux. Every
// mutating route is SameOrigin (JSON, same origin; go-bridgeui:
// server.go:215-287) around the credential guard.
func (p *pairing) register(mux *http.ServeMux) {
	servePage(mux, "pairing")
	serveAssets(mux, "page.js", "page.css") // what both pages share

	mux.HandleFunc("GET /api/pairing", p.handleState)
	mux.Handle("GET /api/pairing/qr.svg", p.credential(http.HandlerFunc(p.handleQR)))
	for path, h := range p.mutating() {
		mux.Handle("POST "+path, bridgeui.SameOrigin(p.credential(h)))
	}
}

// servePage serves an embedded page: its HTML and script.
func servePage(mux *http.ServeMux, name string) {
	serveAssets(mux, name+".html", name+".js")
}

func serveAssets(mux *http.ServeMux, names ...string) {
	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		// Embedded path is a compile-time constant.
		panic("web: embed sub fs: " + err.Error())
	}
	files := revalidating(http.FileServerFS(sub))
	for _, name := range names {
		mux.Handle("GET /"+name, files)
	}
}

// mutating lists the POST routes; the tests walk it.
func (p *pairing) mutating() map[string]http.Handler {
	return map[string]http.Handler{
		"/api/pairing/trust":  http.HandlerFunc(p.handleTrust),
		"/api/pairing/accept": p.skiAction(p.d.Trust.Accept, "accept"),
		"/api/pairing/deny":   p.skiAction(p.d.Trust.Deny, "deny"),
		"/api/pairing/remove": http.HandlerFunc(p.handleRemove),
		"/api/pairing/export": http.HandlerFunc(p.handleExport),
		"/api/pairing/import": http.HandlerFunc(p.handleImport),
	}
}

// privileged: with Basic auth on, every request is
// authenticated; without it only this computer and the Ingress proxy may see
// the secret and the QR code, change trust and move the key. A proxy on this
// computer connects from loopback too, so loopback counts only when the
// request names this computer as local and no proxy says that it passed it on.
// A proxy that rewrites the Host header and adds nothing is not recognised;
// docs/commissioning.md asks for the password there.
func (p access) privileged(r *http.Request) bool {
	if p.authOn {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.Equal(net.ParseIP(IngressProxy)) || ip.IsLoopback() && localHost(r.Host) && !forwarded(r)
}

// localHost reports whether host, a request's Host header, is localhost or a
// loopback address, with or without a port.
func localHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

// forwarded reports whether a proxy says that it passed r on.
func forwarded(r *http.Request) bool {
	for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "Via"} {
		if len(r.Header.Values(name)) > 0 {
			return true
		}
	}
	return false
}

// errLocked is the answer to a request without access; the pages show it.
var errLocked = errors.New("set WEB_USER and WEB_PASSWORD, or open the page on this computer as localhost or through Home Assistant Ingress")

// check returns errLocked for an unprivileged request.
func (p access) check(r *http.Request) error {
	if p.privileged(r) {
		return nil
	}
	return errLocked
}

// credential answers 403 to an unprivileged request.
func (p access) credential(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := p.check(r); err != nil {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Interface is one network interface's addresses.
type Interface struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
}

// HostInterfaces lists the up, non-loopback interfaces with an address,
// restricted to SHIP_INTERFACES when that is set.
func HostInterfaces(only []string) func() []Interface {
	return func() []Interface {
		ifs, err := net.Interfaces()
		if err != nil {
			return nil
		}
		var out []Interface
		for _, ifc := range ifs {
			if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
				continue
			}
			if len(only) > 0 && !slices.Contains(only, ifc.Name) {
				continue
			}
			addrs, err := ifc.Addrs()
			if err != nil {
				continue
			}
			it := Interface{Name: ifc.Name}
			for _, a := range addrs {
				if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
					it.Addresses = append(it.Addresses, n.IP.String())
				}
			}
			if len(it.Addresses) > 0 {
				out = append(out, it)
			}
		}
		return out
	}
}

type trustedView struct {
	SKI       string    `json:"ski"`
	ShipID    string    `json:"ship_id,omitempty"`
	IPv4      string    `json:"ipv4,omitempty"`
	Source    string    `json:"source"`
	Added     time.Time `json:"added,omitzero"`
	Removable bool      `json:"removable"`
	Connected bool      `json:"connected"`
}

type pendingView struct {
	SKI       string    `json:"ski"`
	ShipID    string    `json:"ship_id,omitempty"`
	Brand     string    `json:"brand,omitempty"`
	Model     string    `json:"model,omitempty"`
	FirstSeen time.Time `json:"first_seen"`
}

type stateView struct {
	SKI            string      `json:"ski"`
	SKIGrouped     string      `json:"ski_grouped"`
	ShipID         string      `json:"ship_id"`
	Port           int         `json:"port"`
	Fingerprint    string      `json:"fingerprint,omitempty"`
	Interfaces     []Interface `json:"interfaces"`
	PairingService bool        `json:"pairing_service"`
	// Locked is true when this request may not see the QR code nor act.
	Locked bool `json:"locked"`
	// QRText carries the secret with the Pairing Service on; only for a
	// privileged request.
	QRText  string        `json:"qr_text,omitempty"`
	Trusted []trustedView `json:"trusted"`
	Pending []pendingView `json:"pending"`
	// Multiple warns that more than one box is trusted: the limit server takes
	// one binding.
	Multiple bool `json:"multiple"`
}

func (p *pairing) handleState(w http.ResponseWriter, r *http.Request) {
	ski := p.d.Identity.SKI
	v := stateView{
		SKI: ski, SKIGrouped: groupSKI(ski), ShipID: p.d.Identity.ShipID,
		Port: p.d.Cfg.ShipPort, Fingerprint: fingerprint(p.d.Identity),
		Interfaces: p.d.Interfaces(), PairingService: p.d.Cfg.PairingService,
		Locked:  !p.privileged(r),
		Trusted: []trustedView{}, Pending: []pendingView{},
	}
	if v.Interfaces == nil {
		v.Interfaces = []Interface{}
	}
	if !v.Locked {
		qr, err := p.d.QRText()
		if err != nil {
			p.d.Logger.Warn("web.qr_failed", slog.String("err", err.Error()))
		}
		v.QRText = qr
	}
	box := p.d.Source.Box()
	for _, t := range p.d.Trust.Trusted() {
		v.Trusted = append(v.Trusted, trustedView{
			SKI: t.SKI, ShipID: t.ShipID, IPv4: t.IPv4, Source: t.Source, Added: t.Added, Removable: t.Removable,
			Connected: box.Connected && t.SKI != "" && strings.EqualFold(t.SKI, box.SKI),
		})
	}
	pending := p.d.Trust.Pending()
	for i := range pending {
		q := &pending[i]
		v.Pending = append(v.Pending, pendingView{SKI: q.Identity.SKI, ShipID: q.Identity.ShipID, Brand: q.Brand, Model: q.Model, FirstSeen: q.FirstSeen})
	}
	v.Multiple = len(v.Trusted) > 1
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, v)
}

// fingerprint is the certificate's SHIP fingerprint, as the QR text's
// FPH256 carries it (ship-go v0.7.0: cert.FingerprintFromCertificate).
func fingerprint(id *identity.Identity) string {
	if id == nil || len(id.Certificate.Certificate) == 0 {
		return ""
	}
	leaf, err := x509.ParseCertificate(id.Certificate.Certificate[0])
	if err != nil {
		return ""
	}
	fp, err := cert.FingerprintFromCertificate(leaf)
	if err != nil {
		return ""
	}
	return fp
}

func (p *pairing) handleQR(w http.ResponseWriter, _ *http.Request) {
	text, err := p.d.QRText()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "no QR text: "+err.Error())
		return
	}
	svg, err := qrSVG(text)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	// It carries the secret with the Pairing Service on.
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(svg)
}

type skiRequest struct {
	SKI  string `json:"ski"`
	IPv4 string `json:"ipv4"`
	// ShipID names a box whose SKI is not known yet; only for a removal.
	ShipID string `json:"ship_id"`
}

func (p *pairing) handleTrust(w http.ResponseWriter, r *http.Request) {
	var req skiRequest
	if !decode(w, r, &req) {
		return
	}
	if ip := strings.TrimSpace(req.IPv4); ip != "" {
		if parsed := net.ParseIP(ip); parsed == nil || parsed.To4() == nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%q is not an IPv4 address", ip))
			return
		}
	}
	p.act(w, "trust", req, func() error { return p.d.Trust.Add(compactSKI(req.SKI), req.IPv4) })
}

func (p *pairing) skiAction(f func(string) error, name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req skiRequest
		if !decode(w, r, &req) {
			return
		}
		p.act(w, name, req, func() error { return f(compactSKI(req.SKI)) })
	})
}

func (p *pairing) handleRemove(w http.ResponseWriter, r *http.Request) {
	var req skiRequest
	if !decode(w, r, &req) {
		return
	}
	p.act(w, "remove", req, func() error { return p.d.Trust.Remove(compactSKI(req.SKI), req.ShipID) })
}

func (p *pairing) act(w http.ResponseWriter, name string, req skiRequest, f func() error) {
	if err := f(); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, trust.ErrUnknown) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error())
		return
	}
	p.d.Logger.Info("web.pairing_"+name, slog.String("ski", compactSKI(req.SKI)), slog.String("ship_id", req.ShipID))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type exportRequest struct {
	// PrivateKey adds the key and the pairing secret (the key leaves
	// only by an explicit request).
	PrivateKey bool   `json:"private_key"`
	BoxSKI     string `json:"box_ski"`
}

func (p *pairing) handleExport(w http.ResponseWriter, r *http.Request) {
	var req exportRequest
	if !decode(w, r, &req) {
		return
	}
	box, err := p.exportBox(compactSKI(req.BoxSKI))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	o := identity.ExportOptions{Port: p.d.Cfg.ShipPort, BoxSKI: box, WithKey: req.PrivateKey}
	if req.PrivateKey && p.d.Secret != nil {
		o.Secret = p.d.Secret()
	}
	b, err := identity.ExportEVCC(p.d.Identity, o)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	p.d.Logger.Warn("web.identity_exported", slog.Bool("private_key", req.PrivateKey))
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="evcc-eebus.yaml"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// exportBox is the box SKI for evcc's hems block: the one asked for, which
// must be trusted, else the only trusted box, else none.
func (p *pairing) exportBox(asked string) (string, error) {
	var skis []string
	for _, t := range p.d.Trust.Trusted() {
		if t.SKI != "" {
			skis = append(skis, strings.ToLower(t.SKI))
		}
	}
	switch {
	case asked != "" && !slices.Contains(skis, asked):
		return "", fmt.Errorf("box %s is not trusted", asked)
	case asked != "":
		return asked, nil
	case len(skis) == 1:
		return skis[0], nil
	}
	return "", nil
}

type importRequest struct {
	Certificate string `json:"certificate"`
	PrivateKey  string `json:"private_key"`
	// ConfirmSKI is the new SKI typed by the operator.
	ConfirmSKI string `json:"confirm_ski"`
}

type importAnswer struct {
	Error   string `json:"error,omitempty"`
	OldSKI  string `json:"old_ski"`
	NewSKI  string `json:"new_ski"`
	Restart bool   `json:"restart"`
}

// handleImport replaces the certificate and key: without the new SKI typed it
// only answers old and new SKI; with it identity.Import writes, keeps backups
// and the trust store, and the daemon restarts.
func (p *pairing) handleImport(w http.ResponseWriter, r *http.Request) {
	var req importRequest
	if !decode(w, r, &req) {
		return
	}
	ans := importAnswer{OldSKI: p.d.Identity.SKI}
	newSKI, err := identity.Inspect([]byte(req.Certificate), []byte(req.PrivateKey))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ans.NewSKI = newSKI
	if strings.TrimSpace(req.ConfirmSKI) == "" {
		ans.Error = "type the new SKI to confirm"
		writeJSON(w, http.StatusBadRequest, ans)
		return
	}
	ski, err := identity.Import(identity.ImportOptions{
		DataDir: p.d.Cfg.DataDir, CertPath: p.d.Cfg.CertPath(), KeyPath: p.d.Cfg.KeyPath(),
		CertPEM: []byte(req.Certificate), KeyPEM: []byte(req.PrivateKey),
		ConfirmSKI: compactSKI(req.ConfirmSKI), Now: p.d.Now,
	})
	switch {
	case errors.Is(err, identity.ErrConfirmation):
		ans.Error = err.Error()
		writeJSON(w, http.StatusBadRequest, ans)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	p.d.Logger.Warn("web.identity_imported", slog.String("old_ski", ans.OldSKI), slog.String("new_ski", ski),
		slog.String("hint", "the control box must trust the new SKI"))
	ans.NewSKI, ans.Restart = ski, true
	writeJSON(w, http.StatusOK, ans)
	_ = http.NewResponseController(w).Flush()
	if p.d.Restart != nil {
		// After the answer: the restart cancels the run context, which shuts
		// this server down.
		go p.d.Restart()
	}
}

// compactSKI accepts a SKI as typed: grouped, with colons or dashes.
func compactSKI(s string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", ":", "", "-", "").Replace(strings.TrimSpace(s)))
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// assetsETag fingerprints the embedded pages once; revalidating makes the
// browser check back before reusing them (go-daikin2mqtt:
// internal/web/web.go, after go-bridgeui: server.go:142-189).
var assetsETag = func() string {
	h := fnv.New64a()
	_ = fs.WalkDir(assetsFS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := assetsFS.ReadFile(path)
		if err != nil {
			return err
		}
		_, _ = h.Write([]byte(path))
		_, _ = h.Write(b)
		return nil
	})
	return `"` + strconv.FormatUint(h.Sum64(), 36) + `"`
}()

func revalidating(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", assetsETag)
		next.ServeHTTP(w, r)
	})
}
