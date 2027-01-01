package agent

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/opencode"
)

// IsCLIProtocol reports whether protocol is served by a local CLI backend.
func IsCLIProtocol(protocol string) bool {
	switch protocol {
	case ProtocolCLICodex, ProtocolCLIClaude, ProtocolCLIAntigravity:
		return true
	default:
		return false
	}
}

// BackendIDForProtocol maps an inference protocol to its registered backend ID.
func BackendIDForProtocol(protocol string) string {
	switch protocol {
	case ProtocolCLICodex:
		return BackendCodex
	case ProtocolCLIClaude:
		return BackendClaude
	case ProtocolCLIAntigravity:
		return BackendAntigravity
	default:
		return BackendOpenCode
	}
}

// BackendIDForModel inspects m.APIs and returns the CLI backend ID if any CLI
// protocol is advertised, or BackendOpenCode otherwise.
func BackendIDForModel(m opencode.ConsoleModel) string {
	for _, protocol := range []string{ProtocolCLICodex, ProtocolCLIClaude, ProtocolCLIAntigravity} {
		if _, ok := m.APIs[protocol]; ok {
			return BackendIDForProtocol(protocol)
		}
	}
	return BackendOpenCode
}

// ResolveModel returns the routing for a catalog model, failing closed when
// the model is not a chat model with explicit tool support and a supported
// protocol with a base_url. Preference order: chat-completions, responses,
// messages (Anthropic), generate-content (Gemini), and CLI protocols.
func ResolveModel(m opencode.ConsoleModel) (ModelTarget, error) {
	if strings.TrimSpace(m.ID) == "" || strings.TrimSpace(m.ProviderID) == "" {
		return ModelTarget{}, errors.New("model is missing provider or model ID")
	}
	if !strings.EqualFold(strings.TrimSpace(m.Type), "chat") {
		return ModelTarget{}, errors.New("model is not a chat model")
	}
	if !m.ToolsKnown || !m.ToolsSupported {
		return ModelTarget{}, errors.New("model does not advertise tool support")
	}
	protocols := []string{
		ProtocolChatCompletions,
		ProtocolResponses,
		ProtocolMessages,
		ProtocolGenerateContent,
		ProtocolCLICodex,
		ProtocolCLIClaude,
		ProtocolCLIAntigravity,
	}
	for _, protocol := range protocols {
		api, ok := m.APIs[protocol]
		if !ok || strings.TrimSpace(api.BaseURL) == "" {
			continue
		}
		target := ModelTarget{
			ProviderID: m.ProviderID, ModelID: m.ID, Protocol: protocol,
			BaseURL: strings.TrimSpace(api.BaseURL), ToolsSupported: true,
		}
		if err := target.Validate(); err != nil {
			return ModelTarget{}, err
		}
		return target, nil
	}
	return ModelTarget{}, errors.New("model advertises no supported protocol (chat-completions, responses, messages, generate-content, or cli) with a base_url")
}

// Eligible reports whether the model may be selected for agent runs.
func Eligible(m opencode.ConsoleModel) bool {
	_, err := ResolveModel(m)
	return err == nil
}

// Validate rechecks the routing metadata; adapters call it for every request.
func (t ModelTarget) Validate() error {
	if strings.TrimSpace(t.ProviderID) == "" || strings.TrimSpace(t.ModelID) == "" {
		return errors.New("provider and model IDs are required")
	}
	if !t.ToolsSupported {
		return errors.New("model does not advertise tool support")
	}
	if IsCLIProtocol(t.Protocol) {
		return t.validateCLIEndpoint()
	}
	if t.Protocol != ProtocolChatCompletions && t.Protocol != ProtocolResponses && t.Protocol != ProtocolMessages && t.Protocol != ProtocolGenerateContent {
		return fmt.Errorf("unsupported inference protocol %q", t.Protocol)
	}
	_, err := t.endpoint()
	return err
}

func (t ModelTarget) validateCLIEndpoint() error {
	base := strings.TrimSpace(t.BaseURL)
	if base == "" {
		return errors.New("model base_url is required")
	}
	u, err := url.Parse(base)
	if err != nil || u.User != nil {
		return errors.New("model base_url is invalid")
	}
	if u.Scheme != "cli" {
		return errors.New("CLI model base_url must use cli:// scheme")
	}
	host := strings.TrimSpace(u.Host)
	if host == "" {
		return errors.New("CLI model base_url must specify a backend host")
	}
	expected := BackendIDForProtocol(t.Protocol)
	if host != expected {
		return fmt.Errorf("CLI model base_url host %q does not match backend %q", host, expected)
	}
	return nil
}

// endpoint builds the request URL. https is required except for loopback hosts.
func (t ModelTarget) endpoint() (string, error) { return t.endpointFor(false) }

// endpointFor builds the request URL; stream only matters for Gemini, whose
// streaming route is a different method (streamGenerateContent?alt=sse).
func (t ModelTarget) endpointFor(stream bool) (string, error) {
	base := strings.TrimSpace(t.BaseURL)
	if base == "" {
		return "", errors.New("model base_url is required")
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil {
		return "", errors.New("model base_url is invalid")
	}
	host := u.Hostname()
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback) {
		return "", errors.New("model base_url must use https")
	}
	u.RawQuery, u.Fragment = "", ""
	if t.Protocol == ProtocolGenerateContent {
		return t.geminiEndpoint(u, stream)
	}
	suffix := "/chat/completions"
	switch t.Protocol {
	case ProtocolResponses:
		suffix = "/responses"
	case ProtocolMessages:
		suffix = "/messages"
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, suffix) {
		u.Path += suffix
	}
	return u.String(), nil
}

// FilterEligible returns, in order, the models that may be selected for agent
// runs (chat models with advertised tool support and a supported protocol).
// The input slice is not modified.
func FilterEligible(models []opencode.ConsoleModel) []opencode.ConsoleModel {
	out := make([]opencode.ConsoleModel, 0, len(models))
	for _, m := range models {
		if Eligible(m) {
			out = append(out, m)
		}
	}
	return out
}

// PreferredDefaultModel picks the model used when none is saved: the paid
// Ember 1.1 on OpenCode Go (never its free variant), else a DeepSeek model.
func PreferredDefaultModel(models []opencode.ConsoleModel) (opencode.ConsoleModel, bool) {
	for _, m := range FilterEligible(models) {
		if strings.EqualFold(m.ProviderID, DefaultModelProvider) && strings.EqualFold(m.ID, DefaultModelID) {
			return m, true
		}
	}
	return PreferredDeepSeekModel(models)
}

// PreferredDeepSeekModel searches FilterEligible(models) for the highest-priority
// DeepSeek model:
//  1. Exact case-insensitive ID match in priority order:
//     deepseek-v4-flash, deepseek-v4, deepseek-chat, deepseek-reasoner
//  2. First eligible model whose ID or Name contains "deepseek" (case-insensitive)
//  3. Zero value and false if none match.
func PreferredDeepSeekModel(models []opencode.ConsoleModel) (opencode.ConsoleModel, bool) {
	eligible := FilterEligible(models)
	preferredIDs := []string{
		DefaultDeepSeekModel,
		"deepseek-v4",
		"deepseek-chat",
		"deepseek-reasoner",
	}
	for _, want := range preferredIDs {
		for _, m := range eligible {
			if strings.EqualFold(strings.TrimSpace(m.ID), want) {
				return m, true
			}
		}
	}
	for _, m := range eligible {
		if strings.Contains(strings.ToLower(m.ID), "deepseek") ||
			strings.Contains(strings.ToLower(m.Name), "deepseek") {
			return m, true
		}
	}
	return opencode.ConsoleModel{}, false
}
