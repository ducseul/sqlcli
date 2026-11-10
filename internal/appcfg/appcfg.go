// Package appcfg reads the datasource of a Java application from its own
// configuration file: Spring Boot application.properties / application.yml,
// hibernate.properties, hibernate.cfg.xml or JPA persistence.xml. The
// connection (and its password) then never has to appear on the command line.
package appcfg

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Source is the datasource found in a config file.
type Source struct {
	URL      string   // JDBC URL (or a scheme URL for r2dbc)
	User     string   // empty when the file has none
	Password string   // empty when the file has none or it is encrypted
	Origin   string   // "file: prefix", for messages
	Notes    []string // warnings worth showing the user
}

// Options tunes the lookup.
type Options struct {
	// Select picks one datasource when the file has several: a full key
	// prefix (spring.datasource.secondary) or its last part (secondary).
	Select string
	// Profiles are the active Spring profiles; empty means SPRING_PROFILES_ACTIVE
	// or spring.profiles.active from the file.
	Profiles []string
	// Getenv resolves environment variables; nil means os.Getenv.
	Getenv func(string) string
}

// configNames are tried, in order, when a directory is given.
var configNames = []string{
	"application.properties", "application.yml", "application.yaml",
	"hibernate.properties", "hibernate.cfg.xml", "META-INF/persistence.xml",
}

// configDirs are searched under a directory, in order.
var configDirs = []string{"", "config", "src/main/resources", "src/main/resources/config", "resources"}

// IsConfigPath reports whether arg names an existing config file or a
// directory containing one (optionally followed by "#selector").
func IsConfigPath(arg string) bool {
	path, _ := SplitSelector(arg)
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	if st.IsDir() {
		_, err := Find(path)
		return err == nil
	}
	return kindOf(path) != ""
}

// SplitSelector splits "file#selector". The '#' only counts when the part
// before it exists, so a path that really contains '#' still works.
func SplitSelector(arg string) (path, sel string) {
	if i := strings.LastIndex(arg, "#"); i > 0 {
		if _, err := os.Stat(arg); err != nil {
			if _, err := os.Stat(arg[:i]); err == nil {
				return arg[:i], arg[i+1:]
			}
		}
	}
	return arg, ""
}

// Find returns the first known config file inside dir.
func Find(dir string) (string, error) {
	for _, d := range configDirs {
		for _, n := range configNames {
			p := filepath.Join(dir, d, filepath.FromSlash(n))
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("no application.properties/yml, hibernate.properties, hibernate.cfg.xml or persistence.xml under %s", dir)
}

func kindOf(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".properties":
		return "properties"
	case ".yml", ".yaml":
		return "yaml"
	case ".xml":
		return "xml"
	}
	return ""
}

// Load reads path (a file or a directory, optionally "path#selector") and
// returns its datasource.
func Load(arg string, opt Options) (*Source, error) {
	path, sel := SplitSelector(arg)
	if opt.Select == "" {
		opt.Select = sel
	}
	if opt.Getenv == nil {
		opt.Getenv = os.Getenv
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		if path, err = Find(path); err != nil {
			return nil, err
		}
	}
	if kindOf(path) == "" {
		return nil, fmt.Errorf("%s: unsupported config file (want .properties, .yml, .yaml or .xml)", path)
	}

	docs, err := readDocs(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	profiles := opt.Profiles
	if len(profiles) == 0 {
		profiles = splitList(opt.Getenv("SPRING_PROFILES_ACTIVE"))
	}
	if len(profiles) == 0 {
		base := newProps()
		for _, d := range docs {
			if d.profile == "" {
				base.merge(d.props)
			}
		}
		if e, ok := base.get("spring.profiles.active"); ok {
			profiles = splitList(e.value)
		}
	}
	p := newProps()
	for _, d := range docs {
		if d.profile == "" || profileMatches(d.profile, profiles) {
			p.merge(d.props)
		}
	}
	// application-<profile>.<ext> next to the file overrides it, like Spring.
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	for _, prof := range profiles {
		for _, ext := range []string{".properties", ".yml", ".yaml"} {
			sib := filepath.Join(filepath.Dir(path), stem+"-"+prof+ext)
			if _, err := os.Stat(sib); err != nil {
				continue
			}
			sd, err := readDocs(sib)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", sib, err)
			}
			for _, d := range sd {
				if d.profile == "" || profileMatches(d.profile, profiles) {
					p.merge(d.props)
				}
			}
		}
	}

	r := &resolver{p: p, getenv: opt.Getenv}
	prefix, err := r.pick(opt.Select, path)
	if err != nil {
		return nil, err
	}
	src := &Source{Origin: filepath.Base(path)}
	if prefix != "" {
		src.Origin += ": " + prefix
	}
	if len(profiles) > 0 {
		src.Origin += " (profile " + strings.Join(profiles, ",") + ")"
	}

	urlKey, _ := r.find(prefix, urlNames, false)
	src.URL, err = r.value(urlKey)
	if err != nil {
		return nil, err
	}
	if isEncrypted(src.URL) {
		return nil, fmt.Errorf("%s is encrypted (ENC(...)); sqlcli cannot decrypt it", urlKey)
	}
	src.URL = strings.TrimSpace(src.URL)
	if l := strings.ToLower(src.URL); strings.HasPrefix(l, "r2dbc:") {
		src.URL = src.URL[len("r2dbc:"):]
		if strings.HasPrefix(strings.ToLower(src.URL), "pool:") {
			src.URL = src.URL[len("pool:"):]
		}
	}
	// spring.flyway / spring.liquibase fall back to the main datasource's
	// credentials, as Spring Boot does.
	find := func(names []string) (string, bool) {
		if k, ok := r.find(prefix, names, true); ok {
			return k, true
		}
		return r.find("spring.datasource", names, false)
	}
	if k, ok := find(userNames); ok {
		if src.User, err = r.value(k); err != nil {
			return nil, err
		}
		if isEncrypted(src.User) {
			return nil, fmt.Errorf("%s is encrypted (ENC(...)); give the user with -user", k)
		}
	}
	if k, ok := find(passwordNames); ok {
		pw, err := r.value(k)
		switch {
		case err != nil:
			src.Notes = append(src.Notes, err.Error()+"; password will be prompted")
		case isEncrypted(pw):
			src.Notes = append(src.Notes, k+" is encrypted (ENC(...)); password will be prompted")
		default:
			src.Password = pw
		}
	}
	return src, nil
}

var (
	urlNames      = []string{"url", "jdbcurl"}
	userNames     = []string{"username", "user"}
	passwordNames = []string{"password"}
)

func isEncrypted(v string) bool {
	return strings.HasPrefix(strings.TrimSpace(v), "ENC(")
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// profileMatches evaluates a document's profile condition ("dev", "dev,test",
// "!prod") against the active profiles.
func profileMatches(cond string, active []string) bool {
	for _, c := range splitList(cond) {
		neg := strings.HasPrefix(c, "!")
		c = strings.TrimPrefix(c, "!")
		has := false
		for _, a := range active {
			if strings.EqualFold(a, c) {
				has = true
			}
		}
		if has != neg {
			return true
		}
	}
	return false
}

// ---- flattened key/value store ----

type entry struct{ key, value string }

// props keeps keys in Spring's relaxed form (lower case, no '-' or '_') so
// jdbc-url, jdbcUrl and jdbc_url are the same key.
type props struct {
	m     map[string]entry
	order []string
}

func newProps() *props { return &props{m: map[string]entry{}} }

func norm(k string) string {
	k = strings.ToLower(k)
	return strings.NewReplacer("-", "", "_", "").Replace(k)
}

func (p *props) set(k, v string) {
	n := norm(k)
	if _, ok := p.m[n]; !ok {
		p.order = append(p.order, n)
	}
	p.m[n] = entry{k, v}
}

func (p *props) get(k string) (entry, bool) {
	e, ok := p.m[norm(k)]
	return e, ok
}

func (p *props) merge(o *props) {
	for _, n := range o.order {
		e := o.m[n]
		p.set(e.key, e.value)
	}
}

type doc struct {
	profile string // activation condition, "" = always
	props   *props
}

func readDocs(path string) ([]doc, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	b = bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))
	switch kindOf(path) {
	case "properties":
		return []doc{{props: parseProperties(string(b))}}, nil
	case "yaml":
		return parseYAML(b)
	case "xml":
		p, err := parseXML(b)
		return []doc{{props: p}}, err
	}
	return nil, fmt.Errorf("unsupported file type")
}

// parseProperties reads the java.util.Properties format.
func parseProperties(s string) *props {
	p := newProps()
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimLeft(lines[i], " \t\f")
		if line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		// Join continuation lines (odd number of trailing backslashes).
		for endsWithEscape(line) && i+1 < len(lines) {
			i++
			line = line[:len(line)-1] + strings.TrimLeft(lines[i], " \t\f")
		}
		k, v := splitProperty(line)
		p.set(unescape(k), unescape(v))
	}
	return p
}

func endsWithEscape(s string) bool {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

func splitProperty(line string) (key, value string) {
	i := 0
	for i < len(line) {
		c := line[i]
		if c == '\\' {
			i += 2
			continue
		}
		if c == '=' || c == ':' || c == ' ' || c == '\t' || c == '\f' {
			break
		}
		i++
	}
	if i > len(line) {
		i = len(line)
	}
	key, rest := line[:i], line[i:]
	rest = strings.TrimLeft(rest, " \t\f")
	if rest != "" && (rest[0] == '=' || rest[0] == ':') {
		rest = strings.TrimLeft(rest[1:], " \t\f")
	}
	return key, rest
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			b.WriteByte(c)
			continue
		}
		i++
		switch s[i] {
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 'f':
			b.WriteByte('\f')
		case 'u':
			var r rune
			if i+4 < len(s) {
				if _, err := fmt.Sscanf(s[i+1:i+5], "%04x", &r); err == nil {
					b.WriteRune(r)
					i += 4
					continue
				}
			}
			b.WriteByte('u')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// parseYAML flattens every document of a YAML file. Scalars keep their raw
// text, so a password like 0123 is not turned into the number 123.
func parseYAML(b []byte) ([]doc, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var docs []doc
	for {
		var n yaml.Node
		if err := dec.Decode(&n); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		p := newProps()
		flattenYAML(p, "", &n)
		d := doc{props: p}
		if e, ok := p.get("spring.config.activate.on-profile"); ok {
			d.profile = e.value
		} else if e, ok := p.get("spring.profiles"); ok {
			d.profile = e.value
		}
		docs = append(docs, d)
	}
	return docs, nil
}

func flattenYAML(p *props, prefix string, n *yaml.Node) {
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			flattenYAML(p, prefix, c)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			if prefix != "" {
				k = prefix + "." + k
			}
			flattenYAML(p, k, n.Content[i+1])
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			flattenYAML(p, fmt.Sprintf("%s[%d]", prefix, i), c)
		}
	case yaml.AliasNode:
		if n.Alias != nil {
			flattenYAML(p, prefix, n.Alias)
		}
	case yaml.ScalarNode:
		if prefix != "" {
			v := n.Value
			if n.Tag == "!!null" {
				v = ""
			}
			p.set(prefix, v)
		}
	}
}

// parseXML collects <property name="..."> elements anywhere in the file:
// hibernate.cfg.xml uses the element text, persistence.xml the value attribute.
func parseXML(b []byte) (*props, error) {
	p := newProps()
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return p, nil
			}
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "property" {
			continue
		}
		var name, value string
		hasValue := false
		for _, a := range se.Attr {
			switch a.Name.Local {
			case "name":
				name = a.Value
			case "value":
				value, hasValue = a.Value, true
			}
		}
		if !hasValue {
			var text string
			if err := dec.DecodeElement(&text, &se); err != nil {
				return nil, err
			}
			value = strings.TrimSpace(text)
		}
		if name == "" {
			continue
		}
		// hibernate.cfg.xml may drop the "hibernate." prefix.
		if strings.HasPrefix(name, "connection.") {
			name = "hibernate." + name
		}
		p.set(name, value)
	}
}

// ---- datasource lookup ----

type resolver struct {
	p      *props
	getenv func(string) string
}

// envName is Spring's environment variable form of a property key.
func envName(k string) string {
	k = strings.NewReplacer(".", "_", "-", "", "[", "_", "]", "").Replace(k)
	return strings.ToUpper(k)
}

// raw returns a key's value before placeholder resolution. An environment
// variable in Spring's form (SPRING_DATASOURCE_PASSWORD) overrides the file,
// as it does for the application; keys without a dot are not overridden so
// that USERNAME and friends do not leak in.
func (r *resolver) raw(key string) (string, bool) {
	if strings.Contains(key, ".") {
		if v := r.getenv(envName(key)); v != "" {
			return v, true
		}
	}
	e, ok := r.p.get(key)
	return e.value, ok
}

func (r *resolver) value(key string) (string, error) {
	v, _ := r.raw(key)
	return r.resolve(v, 0)
}

// resolve expands ${name} and ${name:default} placeholders from the
// environment first, then from the file itself.
func (r *resolver) resolve(s string, depth int) (string, error) {
	if depth > 10 {
		return "", fmt.Errorf("placeholder recursion too deep in %q", s)
	}
	var b strings.Builder
	for {
		i := strings.Index(s, "${")
		if i < 0 {
			b.WriteString(s)
			return b.String(), nil
		}
		b.WriteString(s[:i])
		// Find the matching '}' allowing nested ${...} in the default.
		lvl, j := 0, i+2
		for ; j < len(s); j++ {
			if s[j] == '{' && s[j-1] == '$' {
				lvl++
			} else if s[j] == '}' {
				if lvl == 0 {
					break
				}
				lvl--
			}
		}
		if j >= len(s) {
			return "", fmt.Errorf("unterminated placeholder in %q", s)
		}
		inner := s[i+2 : j]
		name, def, hasDef := strings.Cut(inner, ":")
		v, ok := r.lookup(name)
		switch {
		case ok:
		case hasDef:
			v = def
		default:
			return "", fmt.Errorf("placeholder ${%s} is not set (export %s or add it to the file)", name, envName(name))
		}
		v, err := r.resolve(v, depth+1)
		if err != nil {
			return "", err
		}
		b.WriteString(v)
		s = s[j+1:]
	}
}

func (r *resolver) lookup(name string) (string, bool) {
	if v := r.getenv(name); v != "" {
		return v, true
	}
	if v := r.getenv(envName(name)); v != "" {
		return v, true
	}
	if e, ok := r.p.get(name); ok {
		return e.value, true
	}
	return "", false
}

// find returns prefix+"."+name for the first name present. With walkUp the
// parent prefixes are tried too (spring.datasource.hikari.jdbc-url with
// spring.datasource.username), but never the bare top level.
func (r *resolver) find(prefix string, names []string, walkUp bool) (string, bool) {
	for p := prefix; ; {
		for _, n := range names {
			k := n
			if p != "" {
				k = p + "." + n
			}
			if _, ok := r.raw(k); ok {
				return k, true
			}
		}
		if !walkUp || p == "" {
			return "", false
		}
		i := strings.LastIndex(p, ".")
		if i < 0 {
			return "", false
		}
		p = p[:i]
	}
}

type candidate struct {
	prefix string // original spelling
	url    string // resolved, or raw when unresolvable
}

// candidates lists every key prefix with a JDBC / r2dbc url under it.
func (r *resolver) candidates() []candidate {
	var out []candidate
	seen := map[string]bool{}
	for _, n := range r.p.order {
		e := r.p.m[n]
		last, prefix := n, ""
		if i := strings.LastIndex(n, "."); i >= 0 {
			last, prefix = n[i+1:], e.key[:i]
		}
		if last != "url" && last != "jdbcurl" {
			continue
		}
		v, err := r.value(e.key)
		if err != nil {
			if !strings.Contains(e.value, "${") {
				continue
			}
			v = e.value
		}
		l := strings.ToLower(strings.TrimSpace(v))
		if err == nil && !strings.HasPrefix(l, "jdbc:") && !strings.HasPrefix(l, "r2dbc:") {
			continue
		}
		if seen[norm(prefix)] {
			continue
		}
		seen[norm(prefix)] = true
		out = append(out, candidate{prefix, v})
	}
	return out
}

func (r *resolver) pick(sel, path string) (string, error) {
	cs := r.candidates()
	if len(cs) == 0 {
		return "", fmt.Errorf("%s: no JDBC url found (looked for spring.datasource.url, hibernate.connection.url, javax/jakarta.persistence.jdbc.url, *.url, *.jdbc-url)", path)
	}
	list := func() string {
		names := make([]string, len(cs))
		for i, c := range cs {
			names[i] = "  " + c.prefix + "  " + c.url
		}
		sort.Strings(names)
		return strings.Join(names, "\n")
	}
	if sel != "" {
		ns := norm(sel)
		var hit []candidate
		for _, c := range cs {
			np := norm(c.prefix)
			if np == ns || strings.HasSuffix(np, "."+ns) {
				hit = append(hit, c)
			}
		}
		switch len(hit) {
		case 1:
			return hit[0].prefix, nil
		case 0:
			return "", fmt.Errorf("%s: no datasource matches %q; found:\n%s", path, sel, list())
		}
		return "", fmt.Errorf("%s: %q matches several datasources; use the full prefix:\n%s", path, sel, list())
	}
	for _, c := range cs {
		if norm(c.prefix) == "spring.datasource" {
			return c.prefix, nil
		}
	}
	same := true
	for _, c := range cs[1:] {
		if c.url != cs[0].url {
			same = false
		}
	}
	if same {
		return cs[0].prefix, nil
	}
	return "", fmt.Errorf("%s: several datasources found, pick one with FILE#name (e.g. %s#%s):\n%s",
		path, filepath.Base(path), lastPart(cs[0].prefix), list())
}

func lastPart(p string) string {
	if i := strings.LastIndex(p, "."); i >= 0 {
		return p[i+1:]
	}
	return p
}
