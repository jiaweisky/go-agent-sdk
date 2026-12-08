package protocols

import (
	"slices"
	"strings"

	"github.com/jiaweisky/go-agent-sdk/internal/llm/protocols/utils"
	"github.com/jiaweisky/go-agent-sdk/pkg/llm/route"
	"github.com/jiaweisky/go-agent-sdk/pkg/llm/schema"
)

// AuthScheme is the credential convention a protocol expects on the wire.
type ProtocolAuthScheme string

const (
	AuthBearer ProtocolAuthScheme = "bearer"
	AuthHeader ProtocolAuthScheme = "header"
	AuthSigV4  ProtocolAuthScheme = "sigv4"
)

// MediaSource is where a media part's bytes come from (canonical to llm/schema).
type MediaSource = schema.MediaSource

const (
	MediaSourceInline = schema.MediaSourceInline
	MediaSourceURL    = schema.MediaSourceURL
	MediaSourceFile   = schema.MediaSourceFile
)

// ProtocolMediaSupport is a protocol's media descriptor: the MIME types its wire
// can carry and the sources/roles it accepts. It is the **single source of
// truth** the planner reads (empty Sources/Roles mean unconstrained). Lowering
// validates against the same descriptor, so the gate and lowering cannot drift.
type ProtocolMediaSupport struct {
	MIMEs   map[string]struct{}
	Sources []MediaSource
	// NoURLSource lists MIME types that reject a url source even though Sources
	// includes url (e.g. OpenAI Responses documents: input_file takes a file_id or
	// inline data, not a url).
	NoURLSource map[string]struct{}
	// NoInlineSource lists MIME types that reject an inline source even though
	// Sources includes inline (e.g. OpenAI Chat documents: file_id only).
	NoInlineSource map[string]struct{}
	// SourceMIMEs optionally narrows a source to specific MIME types. A missing
	// source entry means the source is not additionally narrowed.
	SourceMIMEs map[MediaSource]map[string]struct{}
	Roles       []string
}

// AllowsMIME reports whether the wire can carry a MIME type.
func (s ProtocolMediaSupport) AllowsMIME(mime string) bool {
	_, ok := s.MIMEs[mime]
	return ok
}

// AllowsSource reports whether a source is accepted (empty = all).
func (s ProtocolMediaSupport) AllowsSource(source MediaSource) bool {
	return len(s.Sources) == 0 || slices.Contains(s.Sources, source)
}

// AllowsSourceFor reports whether a MIME can be carried from a source: the
// protocol-level source support, narrowed by NoURLSource.
func (s ProtocolMediaSupport) AllowsSourceFor(mime string, source MediaSource) bool {
	if !s.AllowsSource(source) {
		return false
	}
	if narrowed, ok := s.SourceMIMEs[source]; ok {
		if _, allowed := narrowed[strings.ToLower(mime)]; !allowed {
			return false
		}
	}
	switch source {
	case MediaSourceURL:
		if _, blocked := s.NoURLSource[strings.ToLower(mime)]; blocked {
			return false
		}
	case MediaSourceInline:
		if _, blocked := s.NoInlineSource[strings.ToLower(mime)]; blocked {
			return false
		}
	}
	return true
}

// AllowsRole reports whether a message role may carry media (empty = all).
func (s ProtocolMediaSupport) AllowsRole(role string) bool {
	return len(s.Roles) == 0 || slices.Contains(s.Roles, role)
}

// Entry describes how to reach a protocol: the route that speaks it, the auth
// scheme that route expects, and the media its wire format can carry.
type ProtocolEntry struct {
	Route route.Route
	// Scheme is how the credential is applied.
	Scheme ProtocolAuthScheme
	// HeaderName is the header carrying the key when Scheme == AuthHeader.
	HeaderName string
	// Media is the protocol's media descriptor (single source of truth).
	Media ProtocolMediaSupport
}

// registry is the table of supported protocols, keyed by route id. It is
// populated once at init and read-only after.
var registry = map[schema.ProtocolID]ProtocolEntry{
	schema.ProtocolID(OpenAIResponsesHTTPRoute.ID): {
		Route: OpenAIResponsesHTTPRoute, Scheme: AuthBearer,
		Media: ProtocolMediaSupport{
			MIMEs: openaiResponsesMediaMIMESet,
			// Images take a url; documents (pdf) take a file_id or inline data only.
			Sources:     []MediaSource{MediaSourceInline, MediaSourceURL, MediaSourceFile},
			NoURLSource: openaiResponsesDocumentMIMESet,
		},
	},
	schema.ProtocolID(OpenAIChatHTTPRoute.ID): {
		Route: OpenAIChatHTTPRoute, Scheme: AuthBearer,
		// PDF documents take a Files API file_id; images/audio stay inline or url.
		// The wire only accepts media in user messages; tool messages are text.
		Media: ProtocolMediaSupport{
			MIMEs:          openAIChatProfile.MIMEs(),
			Sources:        []MediaSource{MediaSourceInline, MediaSourceURL, MediaSourceFile},
			Roles:          []string{"user"},
			NoInlineSource: openaiChatDocumentMIMESet,
			NoURLSource:    openaiChatDocumentMIMESet,
			SourceMIMEs:    map[MediaSource]map[string]struct{}{MediaSourceFile: openaiChatDocumentMIMESet},
		},
	},
	schema.ProtocolID(OpenAICompatibleChatHTTPRoute.ID): {
		Route: OpenAICompatibleChatHTTPRoute, Scheme: AuthBearer,
		// The wire only accepts media in user messages; tool messages are text.
		Media: ProtocolMediaSupport{
			MIMEs:   openAICompatibleProfile.MIMEs(),
			Sources: []MediaSource{MediaSourceInline, MediaSourceURL},
			Roles:   []string{"user"},
		},
	},
	schema.ProtocolID(DeepSeekChatHTTPRoute.ID): {
		Route: DeepSeekChatHTTPRoute, Scheme: AuthBearer,
		// DeepSeek: images (image_url) + its `file` block (Files API file_id).
		// The wire only accepts media in user messages; tool messages are text.
		Media: ProtocolMediaSupport{
			MIMEs:   deepSeekProfile.MIMEs(),
			Sources: []MediaSource{MediaSourceInline, MediaSourceURL, MediaSourceFile},
			Roles:   []string{"user"},
		},
	},
	schema.ProtocolID(AnthropicMessagesHTTPRoute.ID): {
		Route:      AnthropicMessagesHTTPRoute,
		Scheme:     AuthHeader,
		HeaderName: "x-api-key",
		// Images (`image` block) and documents (`document` block: pdf) accept
		// base64 bytes, a URL, or a provider `file` reference (its Files API;
		// needs the anthropic-beta header, which is model config).
		Media: ProtocolMediaSupport{MIMEs: anthropicMessagesMediaMIMESet, Sources: []MediaSource{MediaSourceInline, MediaSourceURL, MediaSourceFile}},
	},
	schema.ProtocolID(GeminiHTTPRoute.ID): {
		Route:      GeminiHTTPRoute,
		Scheme:     AuthHeader,
		HeaderName: "x-goog-api-key",
		Media:      ProtocolMediaSupport{MIMEs: geminiMediaMIMEs, Sources: []MediaSource{MediaSourceInline, MediaSourceURL, MediaSourceFile}},
	},
	schema.ProtocolID(BedrockConverseProtocol.ID): {
		Route:  BedrockConverseRoute(BedrockConverseProtocol),
		Scheme: AuthSigV4,
		Media:  ProtocolMediaSupport{MIMEs: mediaMIMESet(utils.BedrockMediaMIMEs()), Sources: []MediaSource{MediaSourceInline, MediaSourceFile}},
	},
}

// LookupProtocol returns the entry for a protocol id.
func LookupProtocol(id schema.ProtocolID) (ProtocolEntry, bool) {
	entry, ok := registry[id]
	return entry, ok
}

// MediaFeasible reports whether a media part of the given MIME is feasible for a
// protocol descriptor and a model's declared input modalities. An empty
// modelInput means the model declares no modalities, so only the wire constrains
// it. This is the planner primitive: the runner and the gate read the same
// descriptor.
func MediaFeasible(support ProtocolMediaSupport, modelInput []string, mime string) bool {
	mime = strings.ToLower(mime)
	if !support.AllowsMIME(mime) {
		return false
	}
	if len(modelInput) == 0 {
		return true
	}
	return slices.Contains(modelInput, utils.MediaModality(mime))
}

// MediaAllowed reports whether a protocol can put a media part of the given MIME
// type on the wire and the model accepts its modality.
func MediaAllowed(id schema.ProtocolID, modelInput []string, mime string) bool {
	entry, ok := LookupProtocol(id)
	if !ok {
		return false
	}
	return MediaFeasible(entry.Media, modelInput, mime)
}
