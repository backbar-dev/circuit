package declaration

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// This file ports backbarlib's checks of backbar.yaml on its own
// (check_declaration, check_relax, check_storage, check_routes and
// coarse_forms) from Machine's scripts/server/backbarlib.py. The messages
// are Machine's, word for word, so that an author sees one wording from the
// CLI, an app's CI and the server.

// The limits and forms backbarlib names.
const (
	// MaxRoutes is the most routes the check reads: checking routes grows
	// with the square of their number, and no real app declares hundreds.
	MaxRoutes = 300
	// maxBodyUngranted is the largest max_body that needs no grant (A3).
	maxBodyUngranted = 10_000_000
	minMemory        = 16 << 20
)

// DefaultMemory is A8's default memory ceiling, which Machine applies on
// every server until it reads backbar-server.yaml (B16).
const DefaultMemory = "256m"

var (
	reference     = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	postgresImage = regexp.MustCompile(`^(postgres|postgresql|postgis|timescaledb(-ha)?)$`)
	pgIdentifier  = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
	pgDatabase    = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,33}$`)
)

var pgReserved = []string{"postgres", "template0", "template1"}

// capabilities are the seven Linux capabilities a container may keep (A5).
var capabilities = []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "KILL", "SETUID", "SETGID"}

// platformReferences are the platform settings a value may name as ${NAME}
// (A2.1, A6).
var platformReferences = []string{"BACKBAR_PROXY_ADDRESS"}

// allMethods is A2.3's list, which [any] stands for.
var allMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

// databaseEngines and databaseEnginePrefixes are A2.2's known database
// engines, as the last component of an image's repository.
var (
	databaseEngines = []string{
		"postgres", "postgresql", "postgis", "timescaledb", "pgvector", "mariadb", "mysql", "mysql-server",
		"community-server", "percona", "percona-server", "mongo", "mongodb", "mongodb-community-server",
		"mongodb-enterprise-server", "redis", "redis-stack", "redis-stack-server", "valkey", "keydb", "dragonfly",
		"couchdb", "cassandra", "neo4j", "influxdb", "clickhouse-server", "elasticsearch", "opensearch", "cockroach",
	}
	databaseEnginePrefixes = []string{"postgres-", "postgresql-", "mariadb-", "mysql-", "mongodb-", "redis-", "percona-"}
)

// --- values -----------------------------------------------------------------

// The accessors read a document that has passed its schema, so a missing
// key gives the zero value and a present one has the schema's type.

func mapOf(v any) map[string]any { m, _ := v.(map[string]any); return m }
func listOf(v any) []any         { l, _ := v.([]any); return l }
func strOf(v any) string         { s, _ := v.(string); return s }

func maps(v any) []map[string]any {
	var out []map[string]any
	for _, x := range listOf(v) {
		out = append(out, mapOf(x))
	}
	return out
}

func strs(v any) []string {
	var out []string
	for _, x := range listOf(v) {
		out = append(out, strOf(x))
	}
	return out
}

func has(m map[string]any, k string) bool { _, ok := m[k]; return ok }

// truthy is Python's truth of a value: a list or a mapping that is not
// empty, a true boolean, text that is not empty.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case int64:
		return x != 0
	}
	return true
}

// isAny reports whether methods is exactly [any].
func isAny(methods []string) bool { return len(methods) == 1 && methods[0] == "any" }

// expandMethods is a route's methods with [any] written out (A3). GET
// includes HEAD, which no route names on its own.
func expandMethods(methods []string) []string {
	if slices.Contains(methods, "any") {
		return allMethods
	}
	return methods
}

// sizeBytes is a size (A2.6) in bytes. Sizes are decimal.
func sizeBytes(size string) int64 {
	n, _ := strconv.ParseInt(size[:len(size)-1], 10, 64)
	return n * map[byte]int64{'k': 1000, 'm': 1000_000, 'g': 1000_000_000}[size[len(size)-1]]
}

// memoryBytes is a memory size (A2.6) in bytes. Memory sizes are binary.
func memoryBytes(memory string) int64 {
	n, _ := strconv.ParseInt(memory[:len(memory)-1], 10, 64)
	return n << map[byte]int{'k': 10, 'm': 20, 'g': 30}[memory[len(memory)-1]]
}

// repositoryName is the last component of an image's repository, after any
// registry and before the tag: postgres for ghcr.io/immich-app/postgres:14.
func repositoryName(image string) string {
	name, _, _ := strings.Cut(image, "@")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name, _, _ = strings.Cut(name, ":")
	return name
}

// IsDatabaseEngine reports whether an image is one of A2.2's known database
// engines.
func IsDatabaseEngine(image string) bool {
	name := repositoryName(image)
	if slices.Contains(databaseEngines, name) {
		return true
	}
	for _, p := range databaseEnginePrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// --- the checks within backbar.yaml -------------------------------------------

// ThirdPartyForms lists the forms of A4 a declaration uses, which only a
// third_party grant allows: methods: [any], login: own, outbound: any,
// and websocket or max_body at the top level. The decisions file alone
// tells us whether the owner granted third-party treatment.
func ThirdPartyForms(d map[string]any) []string {
	return thirdPartyForms(d, false)
}

// A4 reserves site-wide keys even when redundant. For A7, only a request
// that changes the treatment of the app can justify keeping its grant.
func thirdPartyForms(d map[string]any, effectiveOnly bool) []string {
	var out []string
	websocket, body := has(d, "websocket"), has(d, "max_body")
	var routes []map[string]any
	if effectiveOnly {
		routes = servingRoutes(d)
		websocket, body = effectiveSiteForms(d, routes)
	} else {
		routes = maps(d["routes"])
	}
	for _, r := range routes {
		if isAny(strs(r["methods"])) {
			out = append(out, "methods: [any]")
			break
		}
	}
	for _, kv := range [][2]string{{"login", "own"}, {"outbound", "any"}} {
		if strOf(d[kv[0]]) == kv[1] {
			out = append(out, kv[0]+": "+kv[1])
		}
	}
	if websocket {
		out = append(out, "websocket at the top level")
	}
	if body {
		out = append(out, "max_body at the top level")
	}
	return out
}

// A site-wide setting counts only if at least one route gains a WebSocket
// or a larger body limit. A3's defaults are separate from the 10m threshold.
func effectiveSiteForms(d map[string]any, routes []map[string]any) (websocket, body bool) {
	var limit int64
	if size, ok := d["max_body"].(string); ok {
		limit = sizeBytes(size)
	}
	for _, r := range routes {
		if d["websocket"] == true && r["who"] != "public" && r["who"] != "webhook" &&
			r["websocket"] != true && slices.Contains(strs(r["methods"]), "GET") {
			websocket = true
		}
		normal := "1m"
		if r["who"] == "webhook" {
			normal = "256k"
		}
		if !has(r, "max_body") && limit > sizeBytes(normal) {
			body = true
		}
	}
	return websocket, body
}

// framableProduct is A2.5's refusal of a third-party product that asks
// browser.framable, which version 1 does not allow.
const framableProduct = "A third-party product cannot ask browser.framable in version 1. Remove browser.framable from backbar.yaml, and its grant from backbar-decisions.yaml (A2.5)."

// asksFramableAsProduct reports whether backbar.yaml asks browser.framable
// and uses a form of A4, which only a third_party grant allows: no
// decisions file can make it valid (A2.5).
func asksFramableAsProduct(d map[string]any) bool {
	return mapOf(d["browser"])["framable"] == true && len(ThirdPartyForms(d)) > 0
}

func counted(names []string) []string {
	n := map[string]int{}
	for _, x := range names {
		n[x]++
	}
	var out []string
	for x, k := range n {
		if k > 1 {
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

func checkDeclaration(d map[string]any) []string {
	var out []string
	bad := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }

	roles := map[string]map[string]any{}
	for _, r := range maps(d["roles"]) {
		name := strOf(r["name"])
		if _, dup := roles[name]; dup {
			bad("roles: the role %s is declared twice.", name)
		}
		roles[name] = r
	}
	var names []string
	for _, s := range maps(d["settings"]) {
		names = append(names, strOf(s["name"]))
	}
	for _, n := range counted(names) {
		bad("settings: the setting %s is declared twice.", n)
	}
	settings := map[string]bool{}
	for _, n := range names {
		settings[n] = true
	}
	var services []string
	for _, s := range maps(d["services"]) {
		services = append(services, strOf(s["name"]))
	}
	for _, n := range counted(services) {
		bad("services: the service %s is declared twice.", n)
	}
	// A form of A4 makes the file a third-party product's, which no grant may
	// make framable, so backbar.yaml alone settles the refusal (A2.5).
	if asksFramableAsProduct(d) {
		out = append(out, framableProduct)
	}

	routes := maps(d["routes"])
	if len(routes) > MaxRoutes {
		bad("routes: %d routes are declared, and the tool reads at most %d. Cover related paths with one pattern.", len(routes), MaxRoutes)
		return out
	}
	for _, r := range routes {
		who, path := strOf(r["who"]), strOf(r["path"])
		if !slices.Contains([]string{"user", "public", "webhook", "platform"}, who) {
			if _, ok := roles[who]; !ok {
				bad("routes: %s names the role %s, which roles does not declare (A2.3).", path, who)
			}
		}
		readers := strs(r["readers"])
		if slices.Contains(readers, "card") {
			bad("routes: %s writes card in readers, and the author never does; Machine adds card to the routes of a card role and of user in an app with card pages (A3).", path)
		}
		if has(r, "card_page") && who != "user" && !truthy(roles[who]["card"]) {
			bad("routes: %s carries card_page, so its who must be user or a role with card: true, which a card can hold (A3).", path)
		}
		if has(r, "readers") && !slices.Contains(readers, "person") {
			bad("routes: %s lists readers without person; a readers list that is given must include person, and network and card add to the people the route admits (A3).", path)
		}
	}
	var cardRoles []string
	for n, r := range roles {
		if truthy(r["card"]) {
			cardRoles = append(cardRoles, n)
		}
	}
	sort.Strings(cardRoles)
	cardPages := false
	for _, r := range routes {
		cardPages = cardPages || has(r, "card_page")
	}
	if len(cardRoles) > 0 && !cardPages {
		bad("roles: %s has card: true, and a card can be made only for an app that declares at least one card page; add card_page to an address of the role, or remove card: true (A3).", strings.Join(cardRoles, ", "))
	}
	out = append(out, checkRoutes(routes)...)
	if len(ThirdPartyForms(d)) > 0 {
		// A third-party product's whole-site rule is one route, never split
		// by method: its own forms post across the site (A4).
		var site []map[string]any
		for _, r := range routes {
			if strOf(r["path"]) == "/**" && strOf(r["who"]) != "public" {
				site = append(site, r)
			}
		}
		split := len(site) > 1
		for _, r := range site {
			split = split || !isAny(strs(r["methods"]))
		}
		if split {
			bad("routes: a third-party product's whole-site rule is one route on /** with methods: [any], and is not split by method, because the product's own pages post across the site (A4).")
		}
	}

	runEnv := mapOf(mapOf(d["run"])["environment"])
	for _, key := range sortedKeys(runEnv) {
		if settings[key] {
			bad("run.environment sets %s, which settings also declares; the operator's value would be replaced by the file's. Remove one of them (A5).", key)
		}
	}
	for _, key := range sortedKeys(runEnv) {
		for _, m := range reference.FindAllStringSubmatch(strOf(runEnv[key]), -1) {
			if !settings[m[1]] && !slices.Contains(platformReferences, m[1]) {
				bad("run.environment names ${%s} in %s, which settings does not declare (A2.1).", m[1], key)
			}
		}
	}
	if mem, ok := mapOf(d["resources"])["memory"].(string); ok && memoryBytes(mem) < minMemory {
		bad("resources.memory: %s is below 16m, the smallest ceiling (A2.6).", mem)
	}
	out = append(out, checkStorage("storage", maps(d["storage"]))...)
	for _, e := range maps(d["storage"]) {
		if strOf(e["backup"]) == "postgres" {
			bad("storage: %s uses backup: postgres, which is for a folder of a service that runs PostgreSQL; the app's own folders use files, sqlite or none (A2.2).", strOf(e["path"]))
		}
	}
	out = append(out, checkRelax("the web service", d)...)
	for _, s := range maps(d["services"]) {
		where := "services: " + strOf(s["name"])
		entries := maps(s["storage"])
		out = append(out, checkStorage(where+"'s storage", entries)...)
		image := strOf(s["image"])
		ownImage := image != "app"
		postgres := ownImage && postgresImage.MatchString(repositoryName(image))
		postgresFolders := 0
		for _, e := range entries {
			if strOf(e["backup"]) == "postgres" {
				postgresFolders++
			}
		}
		if postgresFolders > 0 && !postgres {
			bad("%s uses backup: postgres, which is a dump for a service that runs PostgreSQL, and its image %s does not (A2.2).", where, clean(image))
		}
		env := mapOf(s["environment"])
		if ownImage && IsDatabaseEngine(image) {
			// A2.2: a copy of an engine's files taken while it writes may
			// not restore, so files and sqlite, written or by default,
			// never apply.
			for _, e := range entries {
				kind, backup := strOf(e["kind"]), defaultBackup(e)
				switch {
				case kind == "cache":
					bad("%s's folder %s is a cache folder, and its image %s is a known database engine, which declares no cache folder; a Redis used only as a cache declares the folder as data with backup: none and its grant (A2.2).", where, strOf(e["path"]), clean(image))
				case backup == "files" || backup == "sqlite":
					how := "takes the default backup, files"
					if has(e, "backup") {
						how = "uses backup: " + backup
					}
					bad("%s's folder %s %s, and its image %s is a known database engine, whose files copied while it writes may not restore; state backup: postgres where it applies, or none with its grant (A2.2).", where, strOf(e["path"]), how, clean(image))
				}
			}
		}
		if postgresFolders > 1 {
			bad("%s has more than one backup: postgres folder, and a PostgreSQL service keeps its data in one; list that folder alone (A2.2).", where)
		}
		out = append(out, checkRelax(where, s)...)
		if !ownImage && (has(s, "relax") || has(s, "capabilities")) {
			bad("%s runs the app's image, so it shares the web service's relax and capabilities and declares none of its own (A5).", where)
		}
		if postgres {
			name, named := env["POSTGRES_DB"].(string)
			user := "postgres"
			if u, ok := env["POSTGRES_USER"]; ok {
				user = strOf(u)
			}
			switch {
			case !named || !pgDatabase.MatchString(name) || !pgIdentifier.MatchString(user):
				bad("%s runs PostgreSQL, so it must set POSTGRES_DB, and any POSTGRES_USER, to a plain name of lower-case letters, digits and _ that does not begin with a digit, such as POSTGRES_DB: records; the backup dumps that database by name (A5).", where)
			case slices.Contains(pgReserved, name):
				bad("%s keeps its data in the database %s, which a restore cannot replace while the server holds it; set POSTGRES_DB to a name of the app's own, such as POSTGRES_DB: records (A5).", where, name)
			}
		}
		if mem, ok := s["memory"].(string); ok && memoryBytes(mem) < minMemory {
			bad("%s asks for memory: %s, below 16m, the smallest ceiling (A2.6).", where, mem)
		}
		for _, key := range sortedKeys(env) {
			for _, m := range reference.FindAllStringSubmatch(strOf(env[key]), -1) {
				if !settings[m[1]] && !slices.Contains(platformReferences, m[1]) {
					bad("%s's environment names ${%s} in %s, which settings does not declare (A5).", where, m[1], key)
				}
			}
		}
	}
	return out
}

// defaultBackup is a folder's backup method: its backup, or files for a
// data folder that names none (A2.2), and "" for any other folder.
func defaultBackup(e map[string]any) string {
	if b, ok := e["backup"].(string); ok {
		return b
	}
	if strOf(e["kind"]) == "data" {
		return "files"
	}
	return ""
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// checkRelax checks a container's capabilities: from the seven only, and
// only beside relax: [root] (A2.3, A5).
func checkRelax(where string, c map[string]any) []string {
	var out []string
	caps := strs(c["capabilities"])
	if len(caps) > 0 && !slices.Contains(strs(c["relax"]), "root") {
		out = append(out, fmt.Sprintf("%s keeps capabilities without relax: [root], and a capability does nothing for a container that runs as its own user; add root or remove the capabilities (A2.3, A5).", where))
	}
	sorted := slices.Sorted(slices.Values(capabilities))
	for _, c := range caps {
		if !slices.Contains(capabilities, c) {
			out = append(out, fmt.Sprintf("%s keeps the capability %s, and a container may keep only %s (A5).", where, clean(c), strings.Join(sorted, ", ")))
		}
	}
	return out
}

// Machine uses this part of the folder path in each volume name.
var volumePunctuation = regexp.MustCompile(`[^a-z0-9]+`)

func volumeSlug(path string) string {
	name := strings.Trim(volumePunctuation.ReplaceAllString(strings.ToLower(path), "_"), "_")
	if name == "" {
		return "root"
	}
	return name
}

// checkStorage checks that each folder is listed once, that none holds
// another and that distinct volumes get distinct names (A2.2).
func checkStorage(where string, entries []map[string]any) []string {
	var out, seen []string
	volumes := make(map[string]string)
	for _, e := range entries {
		path := strOf(e["path"])
		for _, other := range seen {
			if path == other || strings.HasPrefix(path, other+"/") || strings.HasPrefix(other, path+"/") {
				out = append(out, fmt.Sprintf("%s: %s and %s are the same folder or one holds the other; list each folder once.", where, other, path))
			}
		}
		seen = append(seen, path)
		if strOf(e["kind"]) == "temp" {
			continue
		}
		name := volumeSlug(path)
		if other, ok := volumes[name]; !ok {
			volumes[name] = path
		} else if other != path {
			out = append(out, fmt.Sprintf("%s: the folders %s and %s would be kept in volumes of the same name, which ends %s; rename one folder (A2.2).", where, other, path, name))
		}
	}
	return out
}

// checkRoutes checks that no method is allowed twice on one pattern (A3).
func checkRoutes(routes []map[string]any) []string {
	var out []string
	var order []string
	byPath := map[string][]map[string]any{}
	for _, r := range routes {
		p := strOf(r["path"])
		if _, ok := byPath[p]; !ok {
			order = append(order, p)
		}
		byPath[p] = append(byPath[p], r)
	}
	for _, p := range order {
		seen := map[string]bool{}
		for _, r := range byPath[p] {
			for _, m := range expandMethods(strs(r["methods"])) {
				if seen[m] {
					out = append(out, fmt.Sprintf("routes: two routes for %s both allow %s; no method may be allowed by two routes on one pattern, and [any] includes every method (A3).", p, m))
				}
				seen[m] = true
			}
		}
	}
	return out
}
