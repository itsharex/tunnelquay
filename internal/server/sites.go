package server

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"time"
)

type siteSettings struct {
	Suffix    string `json:"suffix"`
	HTTPSPort int    `json:"https_port"`
	HTTPPort  int    `json:"http_port"`
}

type siteConfig struct {
	Domain     string `json:"domain"`
	DeviceID   string `json:"device_id"`
	Host       string `json:"host"`
	TargetPort int    `json:"target_port"`
	AllowCIDRs string `json:"allow_cidrs"`
	Enabled    bool   `json:"enabled"`
}

type siteRuntime struct {
	siteConfig
	allow       []netip.Prefix
	targetError string
	peer        *peer
	upstream    *http.Transport
}

type siteView struct {
	siteConfig
	DeviceOnline bool       `json:"device_online"`
	TargetError  string     `json:"target_error,omitempty"`
	CertError    string     `json:"cert_error,omitempty"`
	Expires      *time.Time `json:"expires,omitempty"`
	NextAttempt  *time.Time `json:"next_attempt,omitempty"`
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func dnsName(name string) bool {
	if len(name) > 253 || name == "" {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (s *Server) loadSites() error {
	s.sites = make(map[string]*siteRuntime)
	s.siteSettings = siteSettings{HTTPSPort: 8443, HTTPPort: 8081}
	raw, err := s.Store.Get("site_settings")
	if err != nil {
		return err
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &s.siteSettings); err != nil {
			return err
		}
	}
	var sites []siteConfig
	if err := s.Store.All("sites", &sites); err != nil {
		return err
	}
	for _, cfg := range sites {
		allow, err := parseAllowCIDRs(cfg.AllowCIDRs)
		if err != nil {
			return err
		}
		s.sites[cfg.Domain] = &siteRuntime{siteConfig: cfg, allow: allow}
	}
	return nil
}

func (s *Server) getSiteSettings(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	cfg := s.siteSettings
	s.mu.RUnlock()
	respond(w, 200, cfg)
}

func (s *Server) saveSiteSettings(w http.ResponseWriter, r *http.Request) {
	var cfg siteSettings
	if !decode(w, r, &cfg) {
		return
	}
	cfg.Suffix = strings.ToLower(strings.TrimSpace(cfg.Suffix))
	if cfg.Suffix != "" && (!dnsName(cfg.Suffix) || !strings.Contains(cfg.Suffix, ".") || net.ParseIP(cfg.Suffix) != nil) {
		apiError(w, 400, "invalid_suffix", errors.New("请填写托管域名后缀，例如 apps.example.com"))
		return
	}
	if cfg.HTTPSPort < 1 || cfg.HTTPSPort > 65535 || cfg.HTTPPort < 1 || cfg.HTTPPort > 65535 || cfg.HTTPPort == cfg.HTTPSPort {
		apiError(w, 400, "invalid_ports", errors.New("两个入口须使用不同的有效端口"))
		return
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		apiError(w, 503, "closed", errors.New("服务端正在退出"))
		return
	}
	var prepared *siteGateway
	if cfg.Suffix != "" {
		for domain := range s.sites {
			_, suffix, _ := strings.Cut(domain, ".")
			if suffix != cfg.Suffix {
				apiError(w, 409, "settings_in_use", errors.New("已有站点使用其他后缀"))
				return
			}
		}
		for _, t := range s.tunnels {
			if t.Protocol != "udp" && (t.PublicPort == cfg.HTTPSPort || t.PublicPort == cfg.HTTPPort) {
				apiError(w, 409, "port_in_use", errors.New("入口端口已分配给隧道："+t.Name))
				return
			}
		}
		if s.gateway != nil && (cfg.HTTPSPort != s.siteSettings.HTTPSPort || cfg.HTTPPort != s.siteSettings.HTTPPort) {
			apiError(w, 409, "settings_in_use", errors.New("更换监听端口前请先停用站点入口"))
			return
		}
		if s.gateway == nil {
			var err error
			prepared, err = s.prepareGateway(cfg)
			if err != nil {
				apiError(w, 409, "listen_failed", err)
				return
			}
		}
	}
	raw, err := json.Marshal(cfg)
	if err == nil {
		err = s.Store.Set("site_settings", string(raw))
	}
	if err != nil {
		if prepared != nil {
			prepared.close()
			prepared.cache.Stop()
		}
		apiError(w, 500, "storage_failed", err)
		return
	}
	s.siteSettings = cfg
	if prepared != nil {
		s.startGatewayLocked(prepared)
	}
	if cfg.Suffix == "" && s.gateway != nil {
		for domain := range s.sites {
			s.retireSiteLocked(domain, true)
		}
		s.gateway.close()
		s.gateway = nil
	}
	respond(w, 200, cfg)
}

func (s *Server) listSites(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	items := make([]siteView, 0, len(s.sites))
	for _, site := range s.sites {
		v := siteView{siteConfig: site.siteConfig, DeviceOnline: s.devices[site.DeviceID].Online, TargetError: site.targetError}
		if s.gateway != nil {
			if state := s.gateway.certs[site.Domain]; state != nil {
				v.CertError = state.failure
				if state.pair != nil {
					v.Expires = &state.pair.Leaf.NotAfter
				}
				if state.failure != "" {
					next := state.next
					v.NextAttempt = &next
				}
			}
		}
		items = append(items, v)
	}
	s.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].Domain < items[j].Domain })
	respond(w, 200, items)
}

func (s *Server) saveSite(w http.ResponseWriter, r *http.Request) {
	var cfg siteConfig
	if !decode(w, r, &cfg) {
		return
	}
	cfg.Domain = strings.ToLower(strings.TrimSpace(cfg.Domain))
	cfg.Host = strings.TrimSpace(cfg.Host)
	allow, err := parseAllowCIDRs(cfg.AllowCIDRs)
	if err != nil {
		apiError(w, 400, "invalid_source", err)
		return
	}
	if _, err := netip.ParseAddr(cfg.Host); err != nil && !dnsName(strings.ToLower(cfg.Host)) {
		apiError(w, 400, "invalid_target", errors.New("目标地址须为 IP 或域名"))
		return
	}
	if cfg.TargetPort < 1 || cfg.TargetPort > 65535 {
		apiError(w, 400, "invalid_target", errors.New("目标端口须为 1 至 65535"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	suffix := "." + s.siteSettings.Suffix
	prefix, ok := strings.CutSuffix(cfg.Domain, suffix)
	if !ok || s.siteSettings.Suffix == "" || !dnsLabel.MatchString(prefix) || len(cfg.Domain) > 253 {
		apiError(w, 400, "invalid_domain", errors.New("站点须为托管后缀下的单级子域名"))
		return
	}
	device, ok := s.devices[cfg.DeviceID]
	if !ok || device.Revoked {
		apiError(w, 400, "invalid_device", errors.New("设备不存在或身份已撤销"))
		return
	}
	old := s.sites[cfg.Domain]
	if r.Method == http.MethodPut && (old == nil || r.PathValue("domain") != cfg.Domain) {
		apiError(w, 404, "not_found", errors.New("站点不存在或域名不匹配"))
		return
	}
	if r.Method == http.MethodPost && old != nil {
		apiError(w, 409, "domain_in_use", errors.New("域名已被使用"))
		return
	}
	if err := s.Store.Put("sites", cfg.Domain, cfg); err != nil {
		apiError(w, 500, "storage_failed", err)
		return
	}
	s.retireSiteLocked(cfg.Domain, !cfg.Enabled)
	s.sites[cfg.Domain] = &siteRuntime{siteConfig: cfg, allow: allow}
	s.syncSiteCertificateLocked(cfg.Domain)
	respond(w, 200, cfg)
}

func (s *Server) deleteSite(w http.ResponseWriter, r *http.Request) {
	domain := r.PathValue("domain")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sites[domain] == nil {
		apiError(w, 404, "not_found", errors.New("站点不存在"))
		return
	}
	if _, err := s.Store.DB.Exec("DELETE FROM sites WHERE id=?", domain); err != nil {
		apiError(w, 500, "storage_failed", err)
		return
	}
	s.retireSiteLocked(domain, true)
	delete(s.sites, domain)
	s.syncSiteCertificateLocked(domain)
	respond(w, 200, map[string]bool{"ok": true})
}
