package backbar

import (
	"strings"

	"github.com/backbar-dev/circuit/manifest"
)

// Manifest returns the declaration as a manifest.Manifest, the type the rest
// of the kit reads (egress, ownership, declaration, testkit and the
// generated pages), so that an app whose repository holds backbar.yaml
// needs no app.yaml.
//
// The keys map as follows:
//
//	name, title                  Name, Title
//	site.subdomain, site.port    Subdomain, Port
//	data.class                   DataClass
//	outbound[]                   Outbound, without a mail port: the egress
//	                             client reaches HTTPS hosts only
//	email.purpose                Email.Purpose
//	roles[]                      Roles
//	routes[] with who: webhook   Webhooks, by path
//	routes[] with card_page      CardPages
//	directory[].group            Members
//	circuit.records              Records
//	circuit.libraries            Libraries
//
// The remaining keys (storage, settings, services, browser, resources,
// deploy, run and data.retention) are the platform's, and the kit has no
// use for them.
func (f *File) Manifest() (*manifest.Manifest, error) {
	m := manifest.Manifest{
		Name:      f.Name,
		Title:     f.Title,
		Subdomain: f.Site.Subdomain,
		Port:      f.Site.Port,
		DataClass: manifest.DataClass(f.Data.Class),
		Records:   f.Circuit.Records,
		Libraries: f.Circuit.Libraries,
	}
	for _, o := range f.Outbound {
		if strings.Contains(o.Host, ":") {
			continue
		}
		m.Outbound = append(m.Outbound, manifest.Outbound{Host: o.Host, Purpose: o.Purpose})
	}
	if f.Email != nil {
		m.Email = &manifest.Email{Purpose: f.Email.Purpose}
	}
	for _, r := range f.Roles {
		m.Roles = append(m.Roles, manifest.RoleDecl{Name: r.Name, Label: r.Label, Card: r.Card})
	}
	for _, r := range f.Routes {
		if r.Who == WhoWebhook {
			m.Webhooks = append(m.Webhooks, manifest.Webhook{Path: r.Path})
		}
		if r.CardPage != "" {
			m.CardPages = append(m.CardPages, manifest.CardPage{Path: r.Path, Label: r.CardPage})
		}
	}
	for _, g := range f.Directory {
		m.Members = append(m.Members, g.Group)
	}
	return manifest.FromBackbar(m)
}
