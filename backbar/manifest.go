package backbar

import "github.com/backbar-dev/circuit/manifest"

// Manifest returns the declaration as a manifest.Manifest, the type the rest
// of the kit reads (egress, ownership, declaration, testkit and the
// generated pages), so that an app whose repository holds backbar.yaml
// needs no app.yaml.
//
// The keys map as follows:
//
//	name, title                  Name, Title
//	name                         Subdomain: a copy's subdomain is
//	                             the tool's, and its default is the
//	                             copy's name (A12), so a standalone
//	                             build serves <name>.{$DOMAIN}
//	site.port                    Port, 8080 when absent
//	data.class                   DataClass, and for health the
//	                             HealthAttestation
//	                             compliance/health-attestation.md
//	outbound[]                   Outbound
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
		Subdomain: f.Name,
		Port:      f.Site.PortOrDefault(),
		DataClass: manifest.DataClass(f.Data.Class),
		Records:   f.Circuit.Records,
		Libraries: f.Circuit.Libraries,
	}
	if m.DataClass == manifest.DataHealth {
		m.HealthAttestation = manifest.DefaultHealthAttestation
	}
	for _, o := range f.Outbound {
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
