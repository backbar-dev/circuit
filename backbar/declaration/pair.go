package declaration

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// This file ports backbarlib's check_pair: the checks across backbar.yaml
// (d) and backbar-decisions.yaml (x), where every ask needs its grant and
// every grant its ask (A7). Both have passed their schemas.

// IsThirdParty reports whether a decisions file grants third-party
// treatment (A1, A4).
func IsThirdParty(x map[string]any) bool { return has(mapOf(x["grants"]), "third_party") }

type pairKey struct{ a, b string }

func sortedPairs(s map[pairKey]bool) []pairKey {
	out := make([]pairKey, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].a != out[j].a {
			return out[i].a < out[j].a
		}
		return out[i].b < out[j].b
	})
	return out
}

func minus(a, b map[pairKey]bool) map[pairKey]bool {
	out := map[pairKey]bool{}
	for k := range a {
		if !b[k] {
			out[k] = true
		}
	}
	return out
}

func setMinus(a, b map[string]bool) []string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// jsonList writes a list of text as Python's json.dumps writes it.
func jsonList(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = canonical(x)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

func checkPair(d, x map[string]any, defaultMemory string) []string {
	var out []string
	g := mapOf(x["grants"])
	missing := func(ask, line string) {
		out = append(out, fmt.Sprintf("backbar.yaml asks for %s, and backbar-decisions.yaml does not grant it. Add under grants: %s", ask, line))
	}
	stale := func(grant string) {
		out = append(out, fmt.Sprintf("backbar-decisions.yaml grants %s, which backbar.yaml does not ask for. Remove the grant, which is stale (A7).", grant))
	}
	routes := maps(d["routes"])

	// A separate tier belongs to a declared service (A7).
	if tiers := mapOf(mapOf(x["deploy"])["tiers"]); len(tiers) > 0 {
		services := make(map[string]bool)
		for _, service := range maps(d["services"]) {
			services[strOf(service["name"])] = true
		}
		for _, name := range sortedKeys(tiers) {
			if !services[name] {
				out = append(out, fmt.Sprintf("backbar-decisions.yaml puts the service %s in a tier of its own, and backbar.yaml declares no service of that name. Only a service may have its own tier; the web service stays in the copy's tier (A7).", name))
			}
		}
	}

	// Third-party treatment (A1, A4).
	if !IsThirdParty(x) {
		for _, form := range ThirdPartyForms(d) {
			missing("the third-party form "+form, "third_party: { why: ... }")
		}
	}

	// The data class (A7).
	cls := strOf(mapOf(d["data"])["class"])
	gd, granted := g["data"]
	gcls := strOf(mapOf(gd)["class"])
	switch {
	case cls == "none":
		if granted {
			stale(fmt.Sprintf("data: { class: %s }", gcls))
		}
	case !granted:
		missing("data.class: "+cls, fmt.Sprintf("data: { class: %s, why: ... }", cls))
	case gcls != cls:
		out = append(out, fmt.Sprintf("backbar.yaml declares data.class: %s, and backbar-decisions.yaml grants data: { class: %s }. A grant is spelt as its ask, so they must be the same (A7).", cls, gcls))
	}

	// Public routes and webhooks, by path and method (A7).
	for _, wk := range [][2]string{{"public", "public"}, {"webhook", "webhooks"}} {
		who, key := wk[0], wk[1]
		asked, given := map[pairKey]bool{}, map[pairKey]bool{}
		for _, r := range routes {
			if strOf(r["who"]) == who {
				for _, m := range strs(r["methods"]) {
					asked[pairKey{strOf(r["path"]), m}] = true
				}
			}
		}
		for _, e := range maps(g[key]) {
			for _, m := range strs(e["methods"]) {
				given[pairKey{strOf(e["path"]), m}] = true
			}
		}
		extra := ""
		if key == "webhooks" {
			extra = ", check: ..."
		}
		for _, k := range sortedPairs(minus(asked, given)) {
			missing(fmt.Sprintf("the %s route %s with %s", who, k.a, k.b), fmt.Sprintf("%s: [{ path: %s, methods: [%s]%s, why: ... }]", key, k.a, k.b, extra))
		}
		for _, k := range sortedPairs(minus(given, asked)) {
			stale(fmt.Sprintf("%s for %s with %s", key, k.a, k.b))
		}
	}
	// One webhook route has one check (round 20, I1).
	checksByPath := map[string]map[string]bool{}
	for _, e := range maps(g["webhooks"]) {
		p := strOf(e["path"])
		if checksByPath[p] == nil {
			checksByPath[p] = map[string]bool{}
		}
		checksByPath[p][canonical(e["check"])] = true
	}
	for _, p := range slices.Sorted(func(yield func(string) bool) {
		for p := range checksByPath {
			if !yield(p) {
				return
			}
		}
	}) {
		if n := len(checksByPath[p]); n > 1 {
			out = append(out, fmt.Sprintf("backbar-decisions.yaml grants the webhook %s with %d different checks; the proxy checks a webhook route with one check, so every grant for one address names the same check (A3).", p, n))
		}
	}
	// Readers, for the copy (A3, A7).
	readers := map[string]bool{}
	for _, r := range routes {
		for _, k := range strs(r["readers"]) {
			readers[k] = true
		}
		if has(r, "card_page") {
			readers["card"] = true // Machine adds card to the readers of an app with card pages (A3)
		}
	}
	for _, kl := range [][2]string{
		{"network", "readers: { network: { networks: [...], why: ... } }"},
		{"card", "readers: { card: { why: ... } }"},
	} {
		kind, line := kl[0], kl[1]
		hasGrant := has(mapOf(g["readers"]), kind)
		switch {
		case readers[kind] && !hasGrant:
			missing(kind+" readers", line)
		case hasGrant && !readers[kind]:
			stale("readers." + kind)
		}
	}

	// Outbound (A2.1, A4).
	ask, grant := d["outbound"], g["outbound"]
	if strOf(ask) == "any" {
		if gm, ok := grant.(map[string]any); !ok || gm["any"] != true {
			missing("outbound: any", "outbound: { any: true, why: ... }")
		}
	} else {
		hosts, given := map[string]bool{}, map[string]bool{}
		for _, o := range maps(ask) {
			hosts[strOf(o["host"])] = true
		}
		_, grantIsMap := grant.(map[string]any)
		if !grantIsMap {
			for _, o := range maps(grant) {
				given[strOf(o["host"])] = true
			}
		} else {
			stale("outbound: { any: true }")
		}
		for _, h := range setMinus(hosts, given) {
			missing("the outbound host "+h, fmt.Sprintf("outbound: [{ host: %s, why: ... }]", h))
		}
		for _, h := range setMinus(given, hosts) {
			stale("the outbound host " + h)
		}
	}

	// The browser (A2.5).
	gb := mapOf(g["browser"])
	b, isMap := d["browser"].(map[string]any)
	if !isMap {
		b = map[string]any{}
		if len(gb) > 0 {
			stale("browser")
		}
	}
	askedB, givenB := map[pairKey]bool{}, map[pairKey]bool{}
	for _, h := range maps(b["hosts"]) {
		for _, u := range strs(h["use"]) {
			askedB[pairKey{strOf(h["host"]), u}] = true
		}
	}
	for _, h := range maps(gb["hosts"]) {
		for _, u := range strs(h["use"]) {
			givenB[pairKey{strOf(h["host"]), u}] = true
		}
	}
	for _, k := range sortedPairs(minus(askedB, givenB)) {
		missing(fmt.Sprintf("the browser host %s for %s", k.a, k.b), fmt.Sprintf("browser: { hosts: [{ host: %s, use: [%s], why: ... }] }", k.a, k.b))
	}
	for _, k := range sortedPairs(minus(givenB, askedB)) {
		stale(fmt.Sprintf("the browser host %s for %s", k.a, k.b))
	}
	// The file check has already refused a product's backbar.yaml that asks
	// framable, so the pair reports the refusal only when the file could not.
	productAsks := asksFramableAsProduct(d)
	if IsThirdParty(x) && (b["framable"] == true || has(gb, "framable")) && !productAsks {
		out = append(out, framableProduct)
	}
	for _, key := range []string{"inline_scripts", "inline_styles", "framable"} {
		if key == "framable" && (IsThirdParty(x) || productAsks) {
			continue
		}
		line := fmt.Sprintf("browser: { %s: { why: ... } }", key)
		if key == "framable" {
			line = "browser: { framable: { copies: [...], why: ... } }"
		}
		switch {
		case b[key] == true && !has(gb, key):
			missing("browser."+key, line)
		case has(gb, key) && b[key] != true:
			stale("browser." + key)
		}
	}

	// Email and the directory (A2.1).
	switch {
	case has(d, "email") && !has(g, "email"):
		missing("email", "email: { why: ... }")
	case has(g, "email") && !has(d, "email"):
		stale("email")
	}
	askedG, givenG := map[string]bool{}, map[string]bool{}
	for _, e := range maps(d["directory"]) {
		askedG[strOf(e["group"])] = true
	}
	for _, e := range maps(g["directory"]) {
		givenG[strOf(e["group"])] = true
	}
	for _, grp := range setMinus(askedG, givenG) {
		missing("the directory group "+grp, fmt.Sprintf("directory: [{ group: %s, why: ... }]", grp))
	}
	for _, grp := range setMinus(givenG, askedG) {
		stale("the directory group " + grp)
	}

	// max_body above 10m, per route, and for a third-party product the
	// site (A3, A4).
	askedM, givenM := map[pairKey]bool{}, map[pairKey]bool{}
	for _, r := range routes {
		if s, ok := r["max_body"].(string); ok && sizeBytes(s) > maxBodyUngranted {
			askedM[pairKey{strOf(r["path"]), s}] = true
		}
	}
	if s, ok := d["max_body"].(string); ok && sizeBytes(s) > maxBodyUngranted {
		askedM[pairKey{"/**", s}] = true
	}
	for _, e := range maps(g["max_body"]) {
		givenM[pairKey{strOf(e["path"]), strOf(e["size"])}] = true
	}
	for _, k := range sortedPairs(minus(askedM, givenM)) {
		missing(fmt.Sprintf("max_body %s at %s", k.b, k.a), fmt.Sprintf("max_body: [{ path: %s, size: %s, why: ... }]", k.a, k.b))
	}
	for _, k := range sortedPairs(minus(givenM, askedM)) {
		stale(fmt.Sprintf("max_body %s at %s", k.b, k.a))
	}

	// Memory above the server's default, for the web service and for each
	// service (A7: resources.memory and resources.services).
	limit := memoryBytes(defaultMemory)
	gr := mapOf(g["resources"])
	memory, declared := mapOf(d["resources"])["memory"].(string)
	above := declared && memoryBytes(memory) > limit
	switch {
	case above && strOf(gr["memory"]) != memory:
		missing(fmt.Sprintf("resources.memory: %s, above the server's default of %s", memory, defaultMemory), fmt.Sprintf("resources: { memory: %s, why: ... }", memory))
	case has(gr, "memory") && !above:
		stale("resources.memory: " + strOf(gr["memory"]))
	}
	askedS := map[string]string{}
	for _, s := range maps(d["services"]) {
		if m, ok := s["memory"].(string); ok && memoryBytes(m) > limit {
			askedS[strOf(s["name"])] = m
		}
	}
	givenS := mapOf(gr["services"])
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range askedS {
			if !yield(k) {
				return
			}
		}
	}) {
		size := askedS[name]
		if strOf(givenS[name]) != size {
			missing(fmt.Sprintf("memory: %s for the service %s, above the server's default of %s", size, name, defaultMemory), fmt.Sprintf("resources: { services: { %s: %s }, why: ... }", name, size))
		}
	}
	for _, name := range sortedKeys(givenS) {
		if _, ok := askedS[name]; !ok {
			stale(fmt.Sprintf("resources.services.%s: %s", name, strOf(givenS[name])))
		}
	}

	// A container's relax and capabilities, and a data folder with backup:
	// none, each by grant, spelt as asked (A5, A7). A relax grant with no
	// service is the web service's. Each is compared as a set.
	container := func(e map[string]any) string {
		if s := strOf(e["service"]); s != "" {
			return s
		}
		return "the web service"
	}
	canon := func(c map[string]any) string {
		return strings.Join(slices.Compact(slices.Sorted(slices.Values(strs(c["relax"])))), ",") + "\x00" +
			strings.Join(slices.Compact(slices.Sorted(slices.Values(strs(c["capabilities"])))), ",")
	}
	spelt := func(c map[string]any, svc string) string {
		var parts []string
		if svc != "" {
			parts = append(parts, "service: "+svc)
		}
		parts = append(parts, "relax: "+jsonList(slices.Sorted(slices.Values(strs(c["relax"])))))
		if caps := strs(c["capabilities"]); len(caps) > 0 {
			parts = append(parts, "capabilities: "+jsonList(slices.Sorted(slices.Values(caps))))
		}
		return "relax: [{ " + strings.Join(parts, ", ") + ", why: ... }]"
	}
	relaxCount := map[string]int{}
	for _, e := range maps(g["relax"]) {
		relaxCount[container(e)]++
	}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range relaxCount {
			if !yield(k) {
				return
			}
		}
	}) {
		if n := relaxCount[name]; n > 1 {
			out = append(out, fmt.Sprintf("backbar-decisions.yaml grants relax for %s %d times; keep one grant (A7).", name, n))
		}
	}
	unbackedCount := map[pairKey]int{}
	for _, e := range maps(g["unbacked"]) {
		unbackedCount[pairKey{strOf(e["service"]), strOf(e["path"])}]++
	}
	dupUnbacked := map[pairKey]bool{}
	for k, n := range unbackedCount {
		if n > 1 {
			dupUnbacked[k] = true
		}
	}
	for _, k := range sortedPairs(dupUnbacked) {
		out = append(out, fmt.Sprintf("backbar-decisions.yaml grants unbacked for %s of %s %d times; keep one grant (A7).", k.b, k.a, unbackedCount[k]))
	}
	type askedRelax struct {
		c   map[string]any
		svc string
	}
	askedR := map[string]askedRelax{}
	for _, s := range maps(d["services"]) {
		if truthy(s["relax"]) || truthy(s["capabilities"]) {
			askedR[strOf(s["name"])] = askedRelax{s, strOf(s["name"])}
		}
	}
	if truthy(d["relax"]) || truthy(d["capabilities"]) {
		askedR["the web service"] = askedRelax{d, ""}
	}
	givenR := map[string]map[string]any{}
	for _, e := range maps(g["relax"]) {
		if _, ok := givenR[container(e)]; !ok {
			givenR[container(e)] = e // a second grant is refused above
		}
	}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range askedR {
			if !yield(k) {
				return
			}
		}
	}) {
		a := askedR[name]
		if e, ok := givenR[name]; !ok || canon(e) != canon(a.c) {
			missing("relax for "+name, spelt(a.c, a.svc))
		}
	}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range givenR {
			if !yield(k) {
				return
			}
		}
	}) {
		if _, ok := askedR[name]; !ok {
			stale("relax for " + name)
		}
	}
	askedU, givenU := map[pairKey]bool{}, map[pairKey]bool{}
	for _, e := range maps(d["storage"]) {
		if strOf(e["backup"]) == "none" {
			askedU[pairKey{"app", strOf(e["path"])}] = true
		}
	}
	for _, s := range maps(d["services"]) {
		for _, e := range maps(s["storage"]) {
			if strOf(e["backup"]) == "none" {
				askedU[pairKey{strOf(s["name"]), strOf(e["path"])}] = true
			}
		}
	}
	for _, e := range maps(g["unbacked"]) {
		givenU[pairKey{strOf(e["service"]), strOf(e["path"])}] = true
	}
	for _, k := range sortedPairs(minus(askedU, givenU)) {
		missing(fmt.Sprintf("backup: none for %s of %s", k.b, k.a), fmt.Sprintf("unbacked: [{ service: %s, path: %s, why: ... }]", k.a, k.b))
	}
	for _, k := range sortedPairs(minus(givenU, askedU)) {
		stale(fmt.Sprintf("unbacked for %s of %s", k.b, k.a))
	}

	// Each service with an image of its own is pinned, and only those (A5).
	own := map[string]string{}
	for _, s := range maps(d["services"]) {
		if img := strOf(s["image"]); img != "app" {
			own[strOf(s["name"])] = img
		}
	}
	pins := mapOf(x["services"])
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range own {
			if !yield(k) {
				return
			}
		}
	}) {
		image := own[name]
		pin, ok := pins[name]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("backbar-decisions.yaml pins no image for the service %s. Add under services: %s: %s@sha256:<digest> (A5).", name, name, image))
		case !imageMatches(image, strOf(pin)):
			out = append(out, fmt.Sprintf("backbar-decisions.yaml pins %s for the service %s, which backbar.yaml runs as %s. The pin must name the same image.", clean(strOf(pin)), name, clean(image)))
		}
	}
	for _, name := range sortedKeys(pins) {
		if _, ok := own[name]; !ok {
			stale("a pin for the service " + name)
		}
	}
	// A4: a product's main container counts as a container with its own
	// image, so A2.2's engine rules apply to it, read from the image the
	// decisions file pins (round 21, I1).
	web, _, _ := strings.Cut(fmt.Sprint(valueOr(x["image"], "")), "@")
	if IsDatabaseEngine(web) {
		for _, e := range maps(d["storage"]) {
			kind, backup := strOf(e["kind"]), defaultBackup(e)
			switch {
			case kind == "cache":
				out = append(out, fmt.Sprintf("storage: the folder %s is a cache folder, and the app's image %s is a known database engine, which declares no cache folder; declare the folder as data with backup: none and its grant (A2.2, A4).", strOf(e["path"]), clean(web)))
			case backup == "files" || backup == "sqlite":
				how := "takes the default backup, files"
				if has(e, "backup") {
					how = "uses backup: " + backup
				}
				out = append(out, fmt.Sprintf("storage: the folder %s %s, and the app's image %s is a known database engine, whose files copied while it writes may not restore; state backup: none with its grant (A2.2, A4).", strOf(e["path"]), how, clean(web)))
			}
		}
	}
	return out
}

func valueOr(v, def any) any {
	if v == nil {
		return def
	}
	return v
}

// imageMatches reports whether a pin (name:tag@sha256:...) pins the image
// backbar.yaml names.
func imageMatches(declared, pin string) bool {
	if strings.Contains(declared, "@") {
		return pin == declared
	}
	name, _, _ := strings.Cut(pin, "@")
	return name == declared
}
