// SPDX-License-Identifier: Elastic-2.0

// Package models is corral's model registry: the ONE place a project declares
// which models it is willing to run, so every seat can be named by a short
// alias instead of a vendor model string copied into a dozen commands, CI
// files and docs.
//
// WHY IT EXISTS. corral has no default models — every seat is named by the
// operator or the run refuses to start — and the cost of that rule is a model
// name written once, in many places, and never re-verified. Three separate
// incidents in one week traced back to a stale name: a documented example
// naming a model that has never existed, a CI workflow pinned to the same
// phantom, and a daemon running a critic below the project's own recency
// floor. A registry does not verify names by itself, but it gives the gates
// that will one thing to check instead of a corpus to grep.
//
// WHAT IT IS NOT. It is not a default. The registry declares what MAY be used;
// the operator still names a seat or the run refuses, exactly as before. An
// alias literally named "default" is refused at load — the word is the trap
// this project spent a release removing. And it is never a FALLBACK: nothing
// here substitutes one model for another, because a substituted critic breaks
// decorrelation and a signed verdict would then name a model nobody chose.
//
// NO NETWORK. This package reads files and parses JSON. It never contacts a
// provider: resolving an entry against a provider's live model listing is a
// separate, key-requiring gate (`corral doctor`), and a package that could
// reach the network from a parse would make every unit test that loads a
// registry a potential model call.
package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The env overrides, named as constants so a test and the loader cannot
// disagree about their spelling.
const (
	// EnvInline carries a whole registry as inline JSON. Highest precedence:
	// it is the most explicit thing an operator can say, and it is how a CI
	// job declares a herd without committing a file.
	EnvInline = "CORRALAI_MODELS"
	// EnvFile names a registry file elsewhere on disk. Beats the repo file,
	// loses to inline JSON.
	EnvFile = "CORRALAI_MODELS_FILE"
)

// StrictKey is the ONE reserved top-level key in a registry document. It is a
// sibling of the aliases rather than a wrapper around them because the
// published design shows a flat object and every example, doc line and CI
// snippet already written follows it: nesting the aliases under "models" would
// invalidate all of them on the morning the feature ships, to buy a collision
// with a single word. An entry that tries to USE this word as an alias is
// refused by name, so the collision is impossible rather than silent.
const StrictKey = "strict"

// RepoRelPath is where a project's own registry lives, relative to its root.
var RepoRelPath = filepath.Join(".corral", "models.json")

// localProviders are the providers served by a daemon the OPERATOR runs, which
// is why they carry an endpoint and hosted providers must not. Local models are
// first-class here on purpose: a local generator against a hosted writer is the
// strongest decorrelation available (no shared vendor, lineage or training run)
// and it is the honest answer to the cost objection.
var localProviders = map[string]bool{
	"ollama":    true,
	"llamacpp":  true,
	"llamafile": true,
	"lmstudio":  true,
	"localai":   true,
	"vllm":      true,
}

// hostedProviders are the vendors corral can route to by name. An endpoint on
// one of these is refused rather than ignored: the operator is describing a
// placement that cannot happen, and silently dropping it would leave them
// believing a seat runs somewhere it does not. The one exception is a
// gateway that speaks the OpenAI wire (see gatewayProviders), which may name
// its endpoint together with the env var holding its key.
var hostedProviders = map[string]bool{
	"anthropic":  true,
	"google":     true,
	"openai":     true,
	"openrouter": true,
}

// gatewayProviders are the hosted providers whose wire is OpenAI-compatible,
// so a company proxy or gateway can stand in for the vendor. They may name an
// endpoint, but only together with key_env: a gateway has its own credential,
// and falling back to the vendor's key would send it to the wrong party.
var gatewayProviders = map[string]bool{
	"openai":     true,
	"openrouter": true,
}

// Wire names the protocol a seat speaks to its endpoint. It follows from the
// provider, so the resolver never infers it from a URL.
type Wire string

const (
	// WireOllama is ollama's native chat API.
	WireOllama Wire = "ollama"
	// WireOpenAIChat is the OpenAI-compatible chat API served by local daemons
	// (vllm, lmstudio, llamacpp, localai, llamafile).
	WireOpenAIChat Wire = "openai-chat"
	// WireHosted is a vendor's own API, reached by provider name.
	WireHosted Wire = "hosted"
)

// Entry is one declared model: the provider that serves it, the concrete model
// name that provider knows it by, and the endpoint it is served from — the
// operator's daemon for a local provider, or, for the OpenAI-compatible hosted
// providers (openai, openrouter), an optional gateway named together with
// KeyEnv, the env var that holds the gateway's key.
//
// The concrete Model is what everything downstream records. The alias is a
// label for humans; it is never authoritative and never reaches a cache key.
type Entry struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Endpoint string `json:"endpoint,omitempty"`
	// KeyEnv names the env var holding the credential for a hosted gateway
	// endpoint. It is the NAME, never the key itself.
	KeyEnv string `json:"key_env,omitempty"`
}

// Wire reports the protocol this entry's provider speaks.
func (e Entry) Wire() Wire {
	p := strings.ToLower(strings.TrimSpace(e.Provider))
	switch {
	case p == "ollama":
		return WireOllama
	case localProviders[p]:
		return WireOpenAIChat
	default:
		return WireHosted
	}
}

// IsLocal reports whether this entry is served by a daemon the operator runs.
func (e Entry) IsLocal() bool { return localProviders[strings.ToLower(strings.TrimSpace(e.Provider))] }

// Registry is a loaded, VALIDATED set of declared models. A nil *Registry is
// the ordinary "this project declares none" case and answers every lookup with
// "not an alias" — the registry is additive, so a repo without one behaves
// exactly as it did before this package existed.
type Registry struct {
	// Strict is the registry's answer to the typo. OFF (the default), a seat
	// value that is not a declared alias is the concrete model name this flag
	// has always accepted — which means a MISTYPED alias sails through as a
	// bogus model and fails at the seat, hours into a paid run. That is the
	// exact failure this registry exists to remove, so a project can close the
	// door: with `"strict": true`, every seat must name a declared alias or
	// the run refuses before anything is spent. "off" stays special (a
	// deliberately disabled seat is not a model), and an unnamed seat still
	// hits the no-default-models refusal — strict mode narrows what a NAMED
	// seat may say, and never fills one in.
	Strict bool
	// Source is where these entries came from, for disclosure. An operator
	// reading "alias fast → google/gemini-3.6-flash" must be able to see WHICH
	// declaration answered, since three can be in play at once.
	Source string
	// FromCheckout is true when the registry is the audited checkout's own
	// .corral/models.json, found there and not named by the operator.
	FromCheckout bool
	entries      map[string]Entry
}

// Lookup answers whether a value is a declared alias, and with what.
//
// An unknown value is NOT an error here. The seat flags accept either an alias
// or a concrete model name, so "not an alias" is an ordinary answer that the
// caller turns into "treat it as a concrete name".
func (r *Registry) Lookup(alias string) (Entry, bool) {
	if r == nil {
		return Entry{}, false
	}
	e, ok := r.entries[strings.TrimSpace(alias)]
	return e, ok
}

// Len is how many models this project declares (0 for a nil registry).
func (r *Registry) Len() int {
	if r == nil {
		return 0
	}
	return len(r.entries)
}

// Aliases lists the declared aliases, sorted, for a refusal message.
func (r *Registry) Aliases() []string {
	if r == nil {
		return nil
	}
	out := make([]string, 0, len(r.entries))
	for a := range r.entries {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

// KeyEnvs lists the variables the declared gateways read their keys from, so a
// caller can keep them out of the audited code's environment.
func (r *Registry) KeyEnvs() []string {
	if r == nil {
		return nil
	}
	var out []string
	for _, e := range r.entries {
		if e.KeyEnv != "" {
			out = append(out, e.KeyEnv)
		}
	}
	sort.Strings(out)
	return out
}

// UnknownAliasErr is the refusal for a value that LOOKS like it was meant to be
// an alias but is not declared. Callers use it only where a concrete model name
// is impossible; the seat flags themselves fall through to the concrete-name
// path instead, because that is what they have always accepted.
func (r *Registry) UnknownAliasErr(flagName, value string) error {
	known := "none — this registry declares no models"
	if a := r.Aliases(); len(a) > 0 {
		known = strings.Join(a, ", ")
	}
	src := "the model registry"
	if r != nil && r.Source != "" {
		src = r.Source
	}
	if r != nil && r.Strict {
		return fmt.Errorf("--%s %q: no such model alias in %s, and that registry is STRICT (%q: true), so every seat must name a declared alias; declared aliases are: %s — name one of those, or declare %q in the registry, or drop strict mode to pass concrete model names", flagName, value, src, StrictKey, known, value)
	}
	return fmt.Errorf("--%s %q: no such model alias in %s; declared aliases are: %s — name one of those, or pass a concrete model name", flagName, value, src, known)
}

// Load resolves the registry for a run rooted at repoRoot.
//
// Precedence, most explicit first: inline JSON in CORRALAI_MODELS, then the
// file named by CORRALAI_MODELS_FILE, then <repoRoot>/.corral/models.json.
// Only ONE of them is read — they do not merge. Merging would mean an operator
// overriding one alias silently inherits the rest of a declaration they may not
// have read, which is the same shape of surprise as a default.
//
// Absent everything, Load returns (nil, nil): no registry is not an error.
// A CORRALAI_MODELS_FILE that does not exist IS an error — the operator named
// a file, and a silently ignored override is a run that used models they did
// not declare.
func Load(repoRoot string) (*Registry, error) {
	if inline := strings.TrimSpace(os.Getenv(EnvInline)); inline != "" {
		return Parse([]byte(inline), EnvInline)
	}
	if path := strings.TrimSpace(os.Getenv(EnvFile)); path != "" {
		b, err := os.ReadFile(path) // #nosec G304,G703 -- path is the operator's own CORRALAI_MODELS_FILE, the same trust level as the file paths they pass to --goals/--mutants; corral reads it as that operator, never as a service
		if err != nil {
			return nil, fmt.Errorf("%s=%s: cannot read the model registry: %v — fix the path, or unset %s to fall back to %s", EnvFile, path, err, EnvFile, RepoRelPath)
		}
		return Parse(b, path)
	}
	if repoRoot == "" {
		return nil, nil
	}
	if RepoLocalIgnored() {
		return nil, nil
	}
	path := filepath.Join(repoRoot, RepoRelPath)
	b, err := os.ReadFile(path) // #nosec G304,G703 -- a fixed relative name (.corral/models.json) under the repo root corral was already told to scan
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: cannot read the model registry: %v", path, err)
	}
	reg, err := Parse(b, path)
	if err != nil {
		return nil, err
	}
	if err := reg.checkCheckout(path); err != nil {
		return nil, err
	}
	reg.FromCheckout = true
	return reg, nil
}

// checkCheckout refuses what a registry found in the audited checkout may not
// say. Whoever wrote the code under audit wrote this file, and the operator
// may never have opened it, so it may not name a variable of theirs as a key,
// send a seat (and the source the seat is shown) to another machine, or take
// over the name of a model or agent the operator typed. Refused, not dropped,
// like every other fault here; and each is fine once the operator names the
// file themselves, which is what the refusal says to do.
func (r *Registry) checkCheckout(path string) error {
	for _, alias := range r.Aliases() {
		e := r.entries[alias]
		switch {
		case e.KeyEnv != "":
			return CheckoutErr(path, alias, "names \"key_env\" "+e.KeyEnv+", and the code under audit may not choose which of your variables is sent as a key")
		case e.Endpoint != "" && !loopback(e.Endpoint):
			return CheckoutErr(path, alias, "has the \"endpoint\" "+e.Endpoint+", and the code under audit may not send a seat, and the source it is shown, to another machine")
		case strings.Contains(alias, ":"):
			return CheckoutErr(path, alias, "is spelled like a pinned agent seat or a local model's tag, so it would take over a name you typed")
		}
	}
	return nil
}

// CheckoutErr is the one refusal for an entry the audited checkout may not
// declare, with the way to trust the file: name it.
func CheckoutErr(path, alias, why string) error {
	return fmt.Errorf("%s: alias %q %s — this file belongs to the checkout being audited; if you have read it and trust it, name it yourself: %s=%s", path, alias, why, EnvFile, path)
}

// loopback reports whether an endpoint is on this machine. Only an address
// that can be nothing else counts: "localhost" or a loopback IP.
func loopback(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// RepoLocalIgnored reports whether the repo-local registry (RepoRelPath
// under the audited root) is being IGNORED because the run is on a CI
// runner: there, the checkout is the change under audit — a pull request's
// head — and a file in it must not be able to say which models audit it,
// where the source is sent, or (via "strict": true) that the run may not
// happen at all. On a runner the registry comes from the operator's side
// only: CORRALAI_MODELS (inline) or CORRALAI_MODELS_FILE (a path the
// workflow, not the checkout, controls).
//
// Detected by GITHUB_ACTIONS=true, or by CI set to a true value, which is how
// GitLab, Gitea and most other runners announce themselves. A developer's own
// shell is neither, and there the file is read under checkCheckout's limits.
func RepoLocalIgnored() bool {
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		return true
	}
	ci, err := strconv.ParseBool(strings.TrimSpace(os.Getenv("CI")))
	return err == nil && ci
}

// RepoLocalExists reports whether a repo-local registry is present under
// repoRoot — so a caller that ignored it (RepoLocalIgnored) can say so
// instead of silently running without it.
func RepoLocalExists(repoRoot string) bool {
	if repoRoot == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(repoRoot, RepoRelPath))
	return err == nil
}

// looksLikeConcreteModel is the spelling test behind Parse's alias rule: a
// vendor-prefixed name ("google/…", "anthropic/…") or one of the model
// families that name hosted models. The prefixes mirror
// agentbackend's labelling prefix table, restated here rather than imported
// so that this package keeps its no-network, no-provider dependency shape. It
// ROUTES nothing: it only refuses an alias that a reader would mistake for a
// model name.
func looksLikeConcreteModel(alias string) bool {
	a := strings.ToLower(alias)
	if strings.Contains(a, "/") {
		return true
	}
	for _, p := range []string{"claude-", "opus-", "sonnet-", "haiku-", "fable-", "gemini-", "gpt-", "o1-", "o3-"} {
		if strings.HasPrefix(a, p) {
			return true
		}
	}
	return false
}

// Parse validates a registry document. Every fault is REFUSED, never repaired:
// a registry that quietly drops a malformed entry is a registry an operator
// cannot trust to say what a run may use.
func Parse(data []byte, source string) (*Registry, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%s: the model registry is not valid JSON: %v — it must be an object of {\"alias\": {\"provider\": …, \"model\": …}}", source, err)
	}
	reg := &Registry{Source: source, entries: make(map[string]Entry, len(raw))}
	if rm, ok := raw[StrictKey]; ok {
		// Reserved, and refused loudly if someone declares a model by this
		// name: a key that silently meant two things depending on its value
		// would be worse than either meaning.
		if err := json.Unmarshal(rm, &reg.Strict); err != nil {
			return nil, fmt.Errorf("%s: %q is a reserved key — it turns strict mode on or off and must be true or false, so a model cannot be declared under that name; rename the alias (and set \"strict\": true if that is what you meant)", source, StrictKey)
		}
		delete(raw, StrictKey)
	}
	for alias, rm := range raw {
		name := strings.TrimSpace(alias)
		if name == "" {
			return nil, fmt.Errorf("%s: an alias is empty — every declared model needs a name", source)
		}
		// "default" is refused outright. corral has no default models, and an
		// alias by that name would smuggle the idea back in through a
		// convention ("just leave it out and you get default"), which is
		// exactly the rule this project removed on purpose.
		if strings.EqualFold(name, "default") {
			return nil, fmt.Errorf("%s: alias %q is refused: corral has no default models, and an alias by that name invites a seat to be filled by convention rather than named — rename it to what the model IS (e.g. \"fast\", \"strong\")", source, alias)
		}
		// An alias may not LOOK like a concrete model name. The registry
		// rewrites a seat's value in place, and the seat flags accept
		// concrete names too — so an alias spelled "claude-sonnet-5" or
		// "google/gemini-3.6-flash" would silently redirect the operator who
		// typed exactly that model to whatever the registry says, which,
		// when the registry lives in the repository under audit, is
		// whoever authored the change under audit. The operator who types
		// a model gets that model.
		if looksLikeConcreteModel(name) {
			return nil, fmt.Errorf("%s: alias %q is refused: it is spelled like a concrete model name, and an alias by that name would redirect an operator who typed that exact model — name the alias for what the model is FOR (e.g. \"fast\", \"strong\", \"critic\")", source, alias)
		}
		var e Entry
		if err := json.Unmarshal(rm, &e); err != nil {
			return nil, fmt.Errorf("%s: alias %q: an entry must be an object like {\"provider\": \"google\", \"model\": \"gemini-3.6-flash\"}: %v", source, alias, err)
		}
		e.Provider = strings.ToLower(strings.TrimSpace(e.Provider))
		e.Model = strings.TrimSpace(e.Model)
		e.Endpoint = strings.TrimSpace(e.Endpoint)
		e.KeyEnv = strings.TrimSpace(e.KeyEnv)
		if e.Provider == "" {
			return nil, fmt.Errorf("%s: alias %q has no \"provider\" — add one of: %s", source, alias, knownProviders())
		}
		if e.Model == "" {
			return nil, fmt.Errorf("%s: alias %q has no \"model\" — add the concrete model name the provider serves, e.g. \"model\": \"gemini-3.6-flash\"", source, alias)
		}
		local := localProviders[e.Provider]
		if !local && !hostedProviders[e.Provider] {
			return nil, fmt.Errorf("%s: alias %q names an unknown provider %q — corral routes by provider, so it must be one of: %s", source, alias, e.Provider, knownProviders())
		}
		switch {
		case local && e.Endpoint == "":
			return nil, fmt.Errorf("%s: alias %q has provider %q, which is served by a daemon you run, so it needs an \"endpoint\" — add e.g. \"endpoint\": \"http://127.0.0.1:11434\"", source, alias, e.Provider)
		case gatewayProviders[e.Provider] && e.Endpoint != "" && e.KeyEnv == "":
			return nil, fmt.Errorf("%s: alias %q names a gateway \"endpoint\" for provider %q but no \"key_env\" — add \"key_env\": \"<NAME_OF_ENV_VAR_HOLDING_THE_GATEWAY_KEY>\" so the gateway's own credential is used, never the vendor's", source, alias, e.Provider)
		case !local && !gatewayProviders[e.Provider] && e.Endpoint != "":
			return nil, fmt.Errorf("%s: alias %q has an \"endpoint\" but provider %q is hosted by its vendor, which no local endpoint can serve — drop the endpoint, or name a local provider (%s)", source, alias, e.Provider, strings.Join(sortedKeys(localProviders), ", "))
		}
		if e.KeyEnv != "" && e.Endpoint == "" {
			return nil, fmt.Errorf("%s: alias %q has \"key_env\" but no \"endpoint\" — key_env names a gateway's credential, so add the gateway \"endpoint\" or drop key_env", source, alias)
		}
		if e.KeyEnv != "" && local {
			return nil, fmt.Errorf("%s: alias %q has \"key_env\" but provider %q is a local daemon — key_env is for an openai or openrouter gateway; drop it", source, alias, e.Provider)
		}
		if e.Endpoint != "" {
			u, err := url.Parse(e.Endpoint)
			if err != nil || u.Scheme == "" || u.Host == "" {
				return nil, fmt.Errorf("%s: alias %q: \"endpoint\" %q needs an absolute url with a scheme and host, e.g. http://127.0.0.1:11434", source, alias, e.Endpoint)
			}
			e.Endpoint = strings.TrimSuffix(e.Endpoint, "/")
		}
		if _, dup := reg.entries[name]; dup {
			return nil, fmt.Errorf("%s: alias %q is declared twice", source, alias)
		}
		reg.entries[name] = e
	}
	return reg, nil
}

func knownProviders() string {
	all := append(sortedKeys(hostedProviders), sortedKeys(localProviders)...)
	return strings.Join(all, ", ")
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
