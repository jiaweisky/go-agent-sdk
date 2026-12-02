package main

import (
	"net/http"
	"net/url"
	"sort"

	config "github.com/jiaweisky/go-agent-sdk/cmd/agentd/config"
)

// introspectDoc carries the loaded configuration and its source path for the
// read-only config/info endpoints (/api/config, /api/info). It is shared by
// every listener; each listener reports its own address in /api/info.
type introspectDoc struct {
	config  config.Config
	path    string
	version string
}

// infoResponse is the GET /api/info body.
type infoResponse struct {
	Version string   `json:"version"`
	PID     int      `json:"pid"`
	Listen  string   `json:"listen,omitempty"`
	Servers []string `json:"servers"`
	A2A     []string `json:"a2a,omitempty"`
}

func validSection(section string) bool {
	switch section {
	case "", "models", "servers", "control", "wrap":
		return true
	}
	return false
}

// writeIntrospectError writes the uniform error envelope, matching the /api/* shape.
func writeIntrospectError(w http.ResponseWriter, status int, code, message string) {
	writeJSONStatus(w, status, map[string]string{"error": code, "message": message})
}

// authorized reports whether the request carries the server's configured
// bearer token. A nil auth (loopback server) authorizes every request; an auth
// whose token is empty denies (validation rejects that config first).
func authorized(req *http.Request, auth *config.AuthConfig) bool {
	if auth == nil {
		return true
	}

	if auth.Token == "" {
		return false
	}

	token := bearerToken(req)
	if token == "" {
		token = req.URL.Query().Get("auth_token")
	}

	return constEq(token, auth.Token)
}

// publicPath reports whether path is an explicitly-configured public route.
func publicPath(patterns []string, path string) bool {
	for _, pattern := range patterns {
		if pattern == path {
			return true
		}
	}

	return false
}

// configSchemaVersion versions the /api/config document; bump on a breaking change.
const configSchemaVersion = 6

// secret reports whether a sensitive value is configured without revealing it.
type secret struct {
	Configured bool `json:"configured"`
	Redacted   bool `json:"redacted,omitempty"`
}

// redact builds the marker for a sensitive scalar value.
func redact(value string) secret {
	return secret{Configured: value != "", Redacted: value != ""}
}

// redactSet builds the marker for a sensitive collection or opaque block.
func redactSet(present bool) secret {
	return secret{Configured: present, Redacted: present}
}

// sanitizeURL strips any userinfo (a possible embedded credential) from a URL,
// so a git repository or upload endpoint like https://user:token@host/... cannot
// leak its secret. A value that is not a URL is returned unchanged.
func sanitizeURL(raw string) string {
	if raw == "" {
		return ""
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.User == nil {
		return raw
	}

	parsed.User = nil

	return parsed.String()
}

// configResponse is the GET /api/config body.
type configResponse struct {
	SchemaVersion int            `json:"schemaVersion"`
	Sources       []sourceView   `json:"sources"`
	Config        configDocument `json:"config"`
}

// configDocument mirrors config.Config with sensitive fields redacted.
type configDocument struct {
	Models           []modelView                     `json:"models"`
	ProviderFileAPIs map[string]*providerFileAPIView `json:"providerFileAPIs,omitempty"`
	Servers          []serverView                    `json:"servers"`
	Control          *controlView                    `json:"control"`
	Wrap             *wrapView                       `json:"wrap"`
}

// sourceView reports where the effective configuration came from.
type sourceView struct {
	Kind string `json:"kind"`
	Path string `json:"path,omitempty"`
}

type modelView struct {
	ID              string          `json:"id"`
	Model           string          `json:"model"`
	ProviderID      string          `json:"providerID,omitempty"`
	ProviderFileAPI string          `json:"providerFileAPI,omitempty"`
	Protocol        string          `json:"protocol"`
	ModelBaseURL    string          `json:"modelBaseURL,omitempty"`
	InputModalities []string        `json:"inputModalities,omitempty"`
	Media           *mediaView      `json:"media,omitempty"`
	InputMIMEs      []string        `json:"inputMIMEs,omitempty"`
	Headers         []string        `json:"headers,omitempty"` // header names only; values are not returned
	Credentials     credentialsView `json:"credentials"`
	ContextLimit    int             `json:"contextLimit"`
	OutputLimit     int             `json:"outputLimit"`
}

type mediaView struct {
	Input []string            `json:"input,omitempty"`
	Forms map[string][]string `json:"forms,omitempty"`
}

type credentialsView struct {
	APIKey secret   `json:"apiKey"`
	AWS    *awsView `json:"aws,omitempty"`
}

type awsView struct {
	Region          string `json:"region,omitempty"`
	AccessKeyID     secret `json:"accessKeyId"`
	SecretAccessKey secret `json:"secretAccessKey"`
	SessionToken    secret `json:"sessionToken"`
}

type serverView struct {
	Name               string               `json:"name"`
	Kind               string               `json:"kind"`
	Listen             string               `json:"listen"`
	Root               string               `json:"root"`
	WorkingDirectory   string               `json:"workingDirectory"`
	ConfigDirs         []string             `json:"configDirs,omitempty"`
	Isolation          *isolationView       `json:"isolation,omitempty"`
	Sandbox            *sandboxView         `json:"sandbox,omitempty"`
	Models             []string             `json:"models,omitempty"`
	DefaultModel       string               `json:"defaultModel,omitempty"`
	Agents             []string             `json:"agents,omitempty"`
	Peers              []a2aPeerView        `json:"peers,omitempty"`
	Host               string               `json:"host,omitempty"`
	PathPrefix         string               `json:"pathPrefix,omitempty"`
	Default            bool                 `json:"default,omitempty"`
	Media              *serverMediaView     `json:"media,omitempty"`
	MCP                []mcpView            `json:"mcp,omitempty"`
	References         []referenceView      `json:"references,omitempty"`
	InboundPermissions []permissionRuleView `json:"inboundPermissions,omitempty"`
	Questions          string               `json:"questions,omitempty"`
	SubagentDepth      int                  `json:"subagentDepth,omitempty"`
	TitleAuto          bool                 `json:"titleAuto,omitempty"`
	DropErroredTurns   *bool                `json:"dropErroredTurns,omitempty"`
	Auth               *authView            `json:"auth,omitempty"`
	TLS                *secret              `json:"tls,omitempty"`
	AllowInsecure      bool                 `json:"allowInsecure,omitempty"`
	// HTTP-only.
	InteractionTimeout  string   `json:"interactionTimeout,omitempty"`
	InteractionFallback string   `json:"interactionFallback,omitempty"`
	SubscriberCapacity  int      `json:"subscriberCapacity,omitempty"`
	PublicRoutes        []string `json:"publicRoutes,omitempty"`
	CORS                []string `json:"cors,omitempty"`
	MaxBodyBytes        int64    `json:"maxBodyBytes,omitempty"`
	// A2A-only.
	BaseURL           string                 `json:"baseURL,omitempty"`
	Cards             map[string]cardView    `json:"cards,omitempty"`
	InboundMedia      string                 `json:"inboundMedia,omitempty"`
	PushNotifications *pushNotificationsView `json:"pushNotifications,omitempty"`
	Signing           *signingView           `json:"signing,omitempty"`
	Transports        []string               `json:"transports,omitempty"`

	KeepAlive string `json:"keepAlive,omitempty"`
}

type isolationView struct {
	Mode    string   `json:"mode"`
	BaseDir string   `json:"baseDir,omitempty"`
	BaseRef string   `json:"baseRef,omitempty"`
	Cow     *cowView `json:"cow,omitempty"`
}

type cowView struct {
	Mode string `json:"mode"`
}

type sandboxView struct {
	Wrapper       string `json:"wrapper"`
	FailurePolicy string `json:"failurePolicy,omitempty"`
	// The policy block (profile, filesystem, network, …) is promoted; it carries
	// no secrets.
	config.SandboxPolicy
}

type providerFileAPIView struct {
	Kind          string   `json:"kind"`
	URL           string   `json:"url,omitempty"`
	IDField       string   `json:"idField,omitempty"`
	HeaderNames   []string `json:"headerNames,omitempty"`
	FieldNames    []string `json:"fieldNames,omitempty"`
	ExpiryStyle   string   `json:"expiryStyle,omitempty"`
	ExpirySeconds int      `json:"expirySeconds,omitempty"`
	MIME          []string `json:"mime,omitempty"`
	MaxBytes      int64    `json:"maxBytes,omitempty"`
	Timeout       string   `json:"timeout,omitempty"`
	ModelHeaders  []string `json:"modelHeaders,omitempty"`
}

type serverMediaView struct {
	Delivery *mediaDeliveryView `json:"delivery,omitempty"`
	Uploads  *mediaUploadsView  `json:"uploads,omitempty"`
}

type mediaUploadsView struct {
	URLHost *storageView `json:"urlHost,omitempty"`
}

type mediaDeliveryView struct {
	InlineLimitBytes *mediaSizeLimitView `json:"inlineLimitBytes,omitempty"`
	// InlineContextCharsPerToken is the inline payload bound relative to the
	// model context window (0 = SDK default, negative = lifted).
	InlineContextCharsPerToken int                 `json:"inlineContextCharsPerToken,omitempty"`
	Prefer                     []string            `json:"prefer,omitempty"`
	AllowUploads               bool                `json:"allowUploads,omitempty"`
	Downsample                 bool                `json:"downsample,omitempty"`
	SpoolDir                   string              `json:"spoolDir,omitempty"`
	MaxBytes                   *mediaSizeLimitView `json:"maxBytes,omitempty"`
}

// mediaSizeLimitView is a per-modality byte budget. It mirrors
// config.MediaSizeLimit with camelCase JSON names, and is omitted entirely when
// no budget is configured.
type mediaSizeLimitView struct {
	Default int64 `json:"default,omitempty"`
	Image   int64 `json:"image,omitempty"`
	Audio   int64 `json:"audio,omitempty"`
	Video   int64 `json:"video,omitempty"`
	File    int64 `json:"file,omitempty"`
}

// storageView is the redacted media-store config. Credential-bearing URLs have
// their userinfo stripped; every secret becomes a configured/redacted marker.
type storageView struct {
	Backend       string          `json:"backend,omitempty"`
	URL           string          `json:"url,omitempty"`
	Auth          string          `json:"auth,omitempty"`
	Username      string          `json:"username,omitempty"`
	Password      secret          `json:"password"`
	Token         secret          `json:"token"`
	Header        string          `json:"header,omitempty"`
	Value         secret          `json:"value"`
	PresignSecret secret          `json:"presignSecret"`
	PresignTTL    string          `json:"presignTTL,omitempty"`
	Root          string          `json:"root,omitempty"`
	ServeBaseURL  string          `json:"serveBaseURL,omitempty"`
	S3            *s3StorageView  `json:"s3,omitempty"`
	COS           *cosStorageView `json:"cos,omitempty"`
}

type s3StorageView struct {
	Endpoint   string `json:"endpoint,omitempty"`
	Region     string `json:"region,omitempty"`
	Bucket     string `json:"bucket,omitempty"`
	AccessKey  secret `json:"accessKey"`
	SecretKey  secret `json:"secretKey"`
	PathStyle  bool   `json:"pathStyle,omitempty"`
	PresignTTL string `json:"presignTTL,omitempty"`
}

type cosStorageView struct {
	Region       string `json:"region,omitempty"`
	Bucket       string `json:"bucket,omitempty"`
	SecretID     secret `json:"secretID"`
	SecretKey    secret `json:"secretKey"`
	SessionToken secret `json:"sessionToken"`
	Endpoint     string `json:"endpoint,omitempty"`
	PresignTTL   string `json:"presignTTL,omitempty"`
}

// cardView mirrors an operator-authored AgentCard override; cards carry no
// secrets.
type cardView struct {
	Name               string            `json:"name,omitempty"`
	Description        string            `json:"description,omitempty"`
	Version            string            `json:"version,omitempty"`
	DocumentationURL   string            `json:"documentationUrl,omitempty"`
	IconURL            string            `json:"iconUrl,omitempty"`
	Provider           *providerView     `json:"provider,omitempty"`
	Skills             []skillView       `json:"skills,omitempty"`
	CardPath           string            `json:"cardPath,omitempty"`
	DefaultInputModes  []string          `json:"defaultInputModes,omitempty"`
	DefaultOutputModes []string          `json:"defaultOutputModes,omitempty"`
	Extended           *extendedCardView `json:"extended,omitempty"`
}

// extendedCardView mirrors an extended-card override.
type extendedCardView struct {
	Name               string        `json:"name,omitempty"`
	Description        string        `json:"description,omitempty"`
	Version            string        `json:"version,omitempty"`
	DocumentationURL   string        `json:"documentationUrl,omitempty"`
	IconURL            string        `json:"iconUrl,omitempty"`
	Provider           *providerView `json:"provider,omitempty"`
	Skills             []skillView   `json:"skills,omitempty"`
	DefaultInputModes  []string      `json:"defaultInputModes,omitempty"`
	DefaultOutputModes []string      `json:"defaultOutputModes,omitempty"`
}

type pushNotificationsView struct {
	Enabled              bool   `json:"enabled"`
	Timeout              string `json:"timeout,omitempty"`
	AllowPrivateNetworks bool   `json:"allowPrivateNetworks,omitempty"`
	FailOnError          bool   `json:"failOnError,omitempty"`
}

type signingView struct {
	KeyFile   string `json:"keyFile,omitempty"`
	KeyID     string `json:"keyID,omitempty"`
	Algorithm string `json:"algorithm,omitempty"`
	JWKSURL   string `json:"jwksURL,omitempty"`
}

type providerView struct {
	Organization string `json:"organization,omitempty"`
	URL          string `json:"url,omitempty"`
}

type skillView struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags,omitempty"`
	Examples    []string `json:"examples,omitempty"`
	InputModes  []string `json:"inputModes,omitempty"`
	OutputModes []string `json:"outputModes,omitempty"`
}

type mcpView struct {
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Redacted bool   `json:"redacted,omitempty"` // command/url/environment/headers omitted
}

type a2aPeerView struct {
	Name        string `json:"name"`
	Endpoint    string `json:"endpoint,omitempty"`
	CardURL     string `json:"cardURL,omitempty"`
	Description string `json:"description,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Redacted    bool   `json:"redacted,omitempty"` // headers omitted
}

type referenceView struct {
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Path        string `json:"path,omitempty"`
	Repository  string `json:"repository,omitempty"`
	Branch      string `json:"branch,omitempty"`
	Description string `json:"description,omitempty"`
	Hidden      *bool  `json:"hidden,omitempty"`
}

type permissionRuleView struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

type authView struct {
	Type  string `json:"type"`
	Token secret `json:"token"`
}

type controlView struct {
	Listen        string    `json:"listen"`
	ProjectListen string    `json:"projectListen,omitempty"`
	MaxLeases     int       `json:"maxLeases,omitempty"`
	Auth          *authView `json:"auth,omitempty"`
}

type wrapView struct {
	Wrapper       string `json:"wrapper"`
	FailurePolicy string `json:"failurePolicy,omitempty"`
	config.SandboxPolicy
}

// buildConfigDocument renders the redacted, optionally filtered document.
func buildConfigDocument(cfg config.Config, section, server string) configDocument {
	doc := configDocument{
		Models:           modelViews(cfg.Models),
		ProviderFileAPIs: providerFileAPIViews(cfg.ProviderFileAPIs),
		Servers:          serverViews(cfg.Servers, server),
	}

	if cfg.Control != nil {
		doc.Control = &controlView{
			Listen:        cfg.Control.Listen,
			ProjectListen: cfg.Control.ProjectListen,
			MaxLeases:     cfg.Control.MaxLeases,
			Auth:          authViewOf(cfg.Control.Auth),
		}
	}

	if cfg.Wrap != nil {
		doc.Wrap = &wrapView{
			Wrapper:       string(cfg.Wrap.Wrapper),
			FailurePolicy: string(cfg.Wrap.FailurePolicy),
			SandboxPolicy: cfg.Wrap.SandboxPolicy,
		}
	}

	switch section {
	case "models":
		doc = configDocument{Models: doc.Models}
	case "servers":
		doc = configDocument{Servers: doc.Servers}
	case "control":
		doc = configDocument{Control: doc.Control}
	case "wrap":
		doc = configDocument{Wrap: doc.Wrap}
	}

	return doc
}

func providerFileAPIViews(profiles map[string]*config.ProviderFileAPI) map[string]*providerFileAPIView {
	if len(profiles) == 0 {
		return nil
	}

	views := make(map[string]*providerFileAPIView, len(profiles))
	for name, profile := range profiles {
		views[name] = providerFileAPIViewOf(profile)
	}

	return views
}

func modelViews(models []config.ModelConfig) []modelView {
	views := make([]modelView, 0, len(models))
	for _, m := range models {
		views = append(views, modelViewOf(m))
	}

	return views
}

func modelViewOf(m config.ModelConfig) modelView {
	v := modelView{
		ID:              m.ID,
		Model:           m.Model,
		ProviderID:      m.ProviderID,
		ProviderFileAPI: m.ProviderFileAPI,
		Protocol:        m.Protocol,
		ModelBaseURL:    m.ModelBaseURL,
		InputModalities: m.InputModalities,
		InputMIMEs:      m.InputMIMEs,
		ContextLimit:    m.ContextLimit,
		OutputLimit:     m.OutputLimit,
		Credentials:     credentialsView{APIKey: redact(m.Credentials.APIKey)},
	}

	if m.Media != nil {
		v.Media = &mediaView{Input: m.Media.Input, Forms: m.Media.Forms}
	}

	if len(m.Headers) > 0 {
		v.Headers = make([]string, 0, len(m.Headers))
		for name := range m.Headers {
			v.Headers = append(v.Headers, name)
		}
		sort.Strings(v.Headers)
	}

	if a := m.Credentials.AWS; a != nil {
		v.Credentials.AWS = &awsView{
			Region:          a.Region,
			AccessKeyID:     redact(a.AccessKeyID),
			SecretAccessKey: redact(a.SecretAccessKey),
			SessionToken:    redact(a.SessionToken),
		}
	}

	return v
}

func serverViewOf(s config.Server) serverView {
	return serverView{
		Name:                s.Name,
		Kind:                string(s.Kind),
		Listen:              s.Listen,
		Root:                s.Root,
		WorkingDirectory:    s.WorkingDirectory,
		ConfigDirs:          s.ConfigDirs,
		Models:              s.Models,
		DefaultModel:        s.DefaultModel,
		Agents:              s.Agents,
		Peers:               a2aPeerViews(s.Peers),
		Host:                s.Host,
		PathPrefix:          s.PathPrefix,
		Default:             s.Default,
		Questions:           string(s.Questions),
		SubagentDepth:       s.SubagentDepth,
		TitleAuto:           s.TitleAuto,
		DropErroredTurns:    s.DropErroredTurns,
		AllowInsecure:       s.AllowInsecure,
		InteractionTimeout:  s.InteractionTimeout,
		InteractionFallback: s.InteractionFallback,
		SubscriberCapacity:  s.SubscriberCapacity,
		PublicRoutes:        s.PublicRoutes,
		CORS:                s.CORS,
		MaxBodyBytes:        s.MaxBodyBytes,
		BaseURL:             s.BaseURL,
		Cards:               cardViews(s.Cards),
		InboundMedia:        string(s.InboundMedia),
		PushNotifications:   pushNotificationsViewOf(s.PushNotifications),
		Signing:             signingViewOf(s.Signing),
		Transports:          transportStrings(s.Transports),
		KeepAlive:           s.KeepAlive,
		Auth:                authViewOf(s.Auth),
		TLS:                 tlsView(s.TLS),
		Isolation:           isolationViewOf(s.Isolation),
		Sandbox:             sandboxViewOf(s.Sandbox),
		Media:               serverMediaViewOf(s.Media),
		MCP:                 mcpViews(s.MCP),
		References:          referenceViews(s.References),
		InboundPermissions:  permissionRuleViews(s.InboundPermissions),
	}
}

func storageViewOf(s *config.StorageConfig) *storageView {
	if s == nil {
		return nil
	}

	return &storageView{
		Backend:       string(s.Backend),
		URL:           sanitizeURL(s.URL),
		Auth:          s.Auth,
		Username:      s.Username,
		Password:      redact(s.Password),
		Token:         redact(s.Token),
		Header:        s.Header,
		Value:         redact(s.Value),
		PresignSecret: redact(s.PresignSecret),
		PresignTTL:    s.PresignTTL,
		Root:          s.Root,
		ServeBaseURL:  sanitizeURL(s.ServeBaseURL),
		S3:            s3StorageViewOf(s.S3),
		COS:           cosStorageViewOf(s.COS),
	}
}

func s3StorageViewOf(s *config.S3Config) *s3StorageView {
	if s == nil {
		return nil
	}

	return &s3StorageView{
		Endpoint:   sanitizeURL(s.Endpoint),
		Region:     s.Region,
		Bucket:     s.Bucket,
		AccessKey:  redact(s.AccessKey),
		SecretKey:  redact(s.SecretKey),
		PathStyle:  s.PathStyle,
		PresignTTL: s.PresignTTL,
	}
}

func cosStorageViewOf(c *config.COSConfig) *cosStorageView {
	if c == nil {
		return nil
	}

	return &cosStorageView{
		Region:       c.Region,
		Bucket:       c.Bucket,
		SecretID:     redact(c.SecretID),
		SecretKey:    redact(c.SecretKey),
		SessionToken: redact(c.SessionToken),
		Endpoint:     sanitizeURL(c.Endpoint),
		PresignTTL:   c.PresignTTL,
	}
}

func cardViews(cards map[string]config.CardConfig) map[string]cardView {
	if len(cards) == 0 {
		return nil
	}

	views := make(map[string]cardView, len(cards))
	for agent, card := range cards {
		views[agent] = cardViewOf(card)
	}

	return views
}

func cardViewOf(c config.CardConfig) cardView {
	v := cardView{
		Name:               c.Name,
		Description:        c.Description,
		Version:            c.Version,
		DocumentationURL:   sanitizeURL(c.DocumentationURL),
		IconURL:            sanitizeURL(c.IconURL),
		CardPath:           c.CardPath,
		DefaultInputModes:  c.DefaultInputModes,
		DefaultOutputModes: c.DefaultOutputModes,
	}

	if c.Provider != nil {
		v.Provider = &providerView{Organization: c.Provider.Organization, URL: sanitizeURL(c.Provider.URL)}
	}

	if len(c.Skills) > 0 {
		v.Skills = skillViews(c.Skills)
	}

	v.Extended = extendedCardViewOf(c.Extended)

	return v
}

func extendedCardViewOf(c *config.ExtendedCardConfig) *extendedCardView {
	if c == nil {
		return nil
	}

	v := &extendedCardView{
		Name:               c.Name,
		Description:        c.Description,
		Version:            c.Version,
		DocumentationURL:   sanitizeURL(c.DocumentationURL),
		IconURL:            sanitizeURL(c.IconURL),
		DefaultInputModes:  c.DefaultInputModes,
		DefaultOutputModes: c.DefaultOutputModes,
	}

	if c.Provider != nil {
		v.Provider = &providerView{Organization: c.Provider.Organization, URL: sanitizeURL(c.Provider.URL)}
	}

	if len(c.Skills) > 0 {
		v.Skills = skillViews(c.Skills)
	}

	return v
}

func skillViews(skills []config.SkillConfig) []skillView {
	out := make([]skillView, 0, len(skills))
	for _, s := range skills {
		out = append(out, skillView{
			ID: s.ID, Name: s.Name, Description: s.Description,
			Tags: s.Tags, Examples: s.Examples, InputModes: s.InputModes, OutputModes: s.OutputModes,
		})
	}

	return out
}

func pushNotificationsViewOf(p *config.PushNotificationsConfig) *pushNotificationsView {
	if p == nil {
		return nil
	}

	return &pushNotificationsView{
		Enabled:              p.Enabled,
		Timeout:              p.Timeout,
		AllowPrivateNetworks: p.AllowPrivateNetworks,
		FailOnError:          p.FailOnError,
	}
}

func signingViewOf(s *config.SigningConfig) *signingView {
	if s == nil {
		return nil
	}

	return &signingView{
		KeyFile:   s.KeyFile,
		KeyID:     s.KeyID,
		Algorithm: s.Algorithm,
		JWKSURL:   sanitizeURL(s.JWKSURL),
	}
}

func transportStrings(transports []config.A2ATransport) []string {
	if len(transports) == 0 {
		return nil
	}

	out := make([]string, 0, len(transports))
	for _, transport := range transports {
		out = append(out, string(transport))
	}

	return out
}

func isolationViewOf(iso *config.IsolationConfig) *isolationView {
	if iso == nil {
		return nil
	}

	v := &isolationView{Mode: string(iso.Mode), BaseDir: iso.BaseDir, BaseRef: iso.BaseRef}
	if iso.Cow != nil {
		v.Cow = &cowView{Mode: string(iso.Cow.Mode)}
	}

	return v
}

func sandboxViewOf(sb *config.SandboxConfig) *sandboxView {
	if sb == nil {
		return nil
	}

	return &sandboxView{
		Wrapper:       string(sb.Wrapper),
		FailurePolicy: string(sb.FailurePolicy),
		SandboxPolicy: sb.SandboxPolicy,
	}
}

func providerFileAPIViewOf(p *config.ProviderFileAPI) *providerFileAPIView {
	if p == nil {
		return nil
	}

	v := &providerFileAPIView{
		Kind:          p.Kind,
		URL:           sanitizeURL(p.URL),
		IDField:       p.IDField,
		ExpiryStyle:   p.Expiry.Style,
		ExpirySeconds: p.Expiry.Seconds,
		MIME:          append([]string(nil), p.MIME.Allowed...),
		MaxBytes:      p.Limits.MaxBytes,
		Timeout:       p.Limits.Timeout,
	}

	for name := range p.Auth.Headers {
		v.HeaderNames = append(v.HeaderNames, name)
	}

	for name := range p.Fields {
		v.FieldNames = append(v.FieldNames, name)
	}

	for name := range p.ModelHeaders {
		v.ModelHeaders = append(v.ModelHeaders, name)
	}

	sort.Strings(v.HeaderNames)
	sort.Strings(v.FieldNames)
	sort.Strings(v.ModelHeaders)

	return v
}

func serverMediaViewOf(m *config.ServerMediaConfig) *serverMediaView {
	if m == nil {
		return nil
	}

	v := &serverMediaView{Delivery: mediaDeliveryViewOf(m.Delivery)}
	if m.Uploads != nil {
		v.Uploads = &mediaUploadsView{URLHost: storageViewOf(m.Uploads.URLHost)}
	}

	return v
}

func mediaDeliveryViewOf(m *config.MediaDeliveryConfig) *mediaDeliveryView {
	if m == nil {
		return nil
	}

	view := &mediaDeliveryView{
		InlineLimitBytes:           mediaSizeLimitViewOf(m.InlineLimitBytes),
		InlineContextCharsPerToken: m.InlineContextCharsPerToken,
		Prefer:                     m.Prefer,
		AllowUploads:               m.AllowUploads,
		Downsample:                 m.Downsample,
		MaxBytes:                   mediaSizeLimitViewOf(m.MaxBytes),
	}

	if m.Spool != nil {
		view.SpoolDir = m.Spool.Dir
	}

	return view
}

// mediaSizeLimitViewOf mirrors a media size budget, or nil when it is unset.
func mediaSizeLimitViewOf(m config.MediaSizeLimit) *mediaSizeLimitView {
	if m == (config.MediaSizeLimit{}) {
		return nil
	}

	return &mediaSizeLimitView{Default: m.Default, Image: m.Image, Audio: m.Audio, Video: m.Video, File: m.File}
}

func tlsView(tls *config.TLS) *secret {
	if tls == nil {
		return nil
	}

	value := redactSet(true)

	return &value
}

func mcpViews(servers []config.MCPServer) []mcpView {
	views := make([]mcpView, 0, len(servers))

	for _, m := range servers {
		views = append(views, mcpView{
			Name:     m.Name,
			Type:     string(m.Type),
			Redacted: len(m.Command) > 0 || m.URL != "" || len(m.Environment) > 0 || len(m.Headers) > 0,
		})
	}

	return views
}

func a2aPeerViews(peers []config.A2APeer) []a2aPeerView {
	views := make([]a2aPeerView, 0, len(peers))

	for _, p := range peers {
		views = append(views, a2aPeerView{
			Name: p.Name, Endpoint: sanitizeURL(p.Endpoint), CardURL: sanitizeURL(p.CardURL),
			Description: p.Description, Mode: p.ModeOrDefault(), Redacted: len(p.Headers) > 0,
		})
	}

	return views
}

func referenceViews(references []config.Reference) []referenceView {
	views := make([]referenceView, 0, len(references))

	for _, r := range references {
		views = append(views, referenceView{
			Name: r.Name, Type: string(r.Type), Path: r.Path, Repository: sanitizeURL(r.Repository),
			Branch: r.Branch, Description: r.Description, Hidden: r.Hidden,
		})
	}

	return views
}

func permissionRuleViews(rules []config.PermissionRule) []permissionRuleView {
	views := make([]permissionRuleView, 0, len(rules))

	for _, p := range rules {
		views = append(views, permissionRuleView{Action: p.Action, Resource: p.Resource, Effect: p.Effect})
	}

	return views
}

func serverViews(servers []config.Server, only string) []serverView {
	views := make([]serverView, 0, len(servers))

	for _, s := range servers {
		if only != "" && s.Name != only {
			continue
		}
		views = append(views, serverViewOf(s))
	}

	return views
}

func authViewOf(a *config.AuthConfig) *authView {
	if a == nil {
		return nil
	}

	return &authView{Type: string(a.Type), Token: redact(a.Token)}
}
