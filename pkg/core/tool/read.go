package tool

import (
	"context"

	"github.com/jiaweisky/go-agent-sdk/pkg/core"
	"github.com/jiaweisky/go-agent-sdk/pkg/jsonschema"
)

const ReadName = "read"

var readSupportedImageMIMEs = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/gif":  true,
	"image/webp": true,
}

// readSupportedMediaMIMEs are the media types the read tool ingests: images
// (normalized) plus audio, video and PDF.
var readSupportedMediaMIMEs = map[string]bool{
	"image/jpeg": true, "image/png": true, "image/gif": true, "image/webp": true,
	"audio/wav": true, "audio/mp3": true, "audio/aiff": true,
	"audio/aac": true, "audio/ogg": true, "audio/flac": true,
	"video/mp4": true, "video/webm": true, "video/quicktime": true,
	"application/pdf": true,
}

type ReadInput struct {
	Path    string `json:"path"`
	Offset  *int   `json:"offset,omitempty"`
	Limit   *int   `json:"limit,omitempty"`
	Display bool   `json:"display,omitempty" jsonschema:"Show this media to the user when reading an image; use it for visuals the user must see."`
}

var ReadInputSchema = jsonschema.Object(
	jsonschema.Required("path", jsonschema.String()),
	jsonschema.Optional("offset", jsonschema.Integer(
		jsonschema.ExclusiveMinimum(0),
		jsonschema.Description("The 1-based directory entry or text line offset to start reading from"),
	)),
	jsonschema.Optional("limit", jsonschema.Integer(
		jsonschema.ExclusiveMinimum(0),
		jsonschema.Maximum(ReadMaxReadLines),
		jsonschema.Description("The maximum number of directory entries or text lines to read"),
	)),
	jsonschema.Optional("display", jsonschema.Boolean(
		jsonschema.Description("Show read media to the user; use it for images the user must see"),
	)),
)

var readEntrySchema = jsonschema.Object(
	jsonschema.Required("path", jsonschema.String()),
	jsonschema.Required("type", jsonschema.Literal("file", "directory")),
)

var readContentSchema = jsonschema.Object(
	jsonschema.Required("uri", jsonschema.String()),
	jsonschema.Optional("name", jsonschema.String()),
	jsonschema.Required("content", jsonschema.String()),
	jsonschema.Required("encoding", jsonschema.Literal("utf8", "base64")),
	jsonschema.Required("mime", jsonschema.String()),
)

var readTextPageSchema = jsonschema.Object(
	jsonschema.Required("type", jsonschema.Literal("text-page")),
	jsonschema.Required("content", jsonschema.String()),
	jsonschema.Required("mime", jsonschema.String()),
	jsonschema.Required("offset", jsonschema.Integer(jsonschema.ExclusiveMinimum(0))),
	jsonschema.Required("truncated", jsonschema.Boolean()),
	jsonschema.Optional("next", jsonschema.Integer(jsonschema.ExclusiveMinimum(0))),
)

var readListPageSchema = jsonschema.Object(
	jsonschema.Required("entries", jsonschema.Array(readEntrySchema)),
	jsonschema.Required("truncated", jsonschema.Boolean()),
	jsonschema.Optional("next", jsonschema.Integer(jsonschema.ExclusiveMinimum(0))),
)

var ReadOutputSchema = jsonschema.Union(readContentSchema, readTextPageSchema, readListPageSchema)

type ReadDeps struct {
	Mutation   core.LocationMutation
	Reader     ReadFileSystem
	Image      core.Image
	Permission core.Permission
	// Guard, when set, is consulted before the path is read.
	Guard core.FileReadGuard
}

func MakeRead(deps ReadDeps) *Def[ReadInput, any, any] {
	return Make(Config[ReadInput, any, any]{
		Description: "Read a text file or supported media (image, audio, video, PDF), page through a large UTF-8 text file by line offset, " +
			"or list a directory page. Relative paths resolve from the current location; absolute paths inside " +
			"it are accepted, while external absolute paths require external_directory approval.",
		Input:  ReadInputSchema,
		Output: ReadOutputSchema,
		ToModelOutput: func(input ReadInput, output any) []Content {
			encoded, ok := output.(map[string]any)
			if !ok {
				return nil
			}
			encoding, _ := encoded["encoding"].(string)
			mime, _ := encoded["mime"].(string)
			if encoding != "base64" || !readSupportedMediaMIMEs[mime] {
				return nil
			}
			data, _ := encoded["content"].(string)
			name := input.Path
			text := "Media read successfully"
			if readSupportedImageMIMEs[mime] {
				text = "Image read successfully"
			}
			return []Content{
				TextContent{Text: text},
				FileContent{Data: data, MIME: mime, Name: &name, UserVisible: input.Display},
			}
		},
		Execute: func(execCtx context.Context, input ReadInput, ctx Context) (any, error) {
			if err := execCtx.Err(); err != nil {
				return nil, err
			}
			result, err := executeRead(execCtx, deps, input, ctx)
			if err != nil {
				return nil, failure(readToolErrorMessage(err, input.Path), err)
			}
			return result, nil
		},
	})
}

func executeRead(execCtx context.Context, deps ReadDeps, input ReadInput, ctx Context) (any, error) {
	source := &core.PermissionSource{
		Type:      core.PermissionSourceTypeTool,
		MessageID: ctx.AssistantMessageID,
		CallID:    ctx.ToolCallID,
	}

	kind := core.LocationMutationKindDirectory
	target, err := deps.Mutation.Resolve(core.LocationMutationResolveInput{Path: input.Path, Kind: &kind})
	if err != nil {
		return nil, err
	}

	if deps.Guard != nil {
		if err := deps.Guard.AllowRead(execCtx, target.Canonical); err != nil {
			return nil, err
		}
	}

	if external := target.ExternalDirectory; external != nil {
		extPerm := core.LocationMutationExternalDirectoryPermission(*external)
		if err := deps.Permission.Assert(core.PermissionAssertInput{
			SessionID: ctx.SessionID,
			Action:    extPerm.Action,
			Resources: extPerm.Resources,
			Save:      extPerm.Save,
			Source:    source,
			Agent:     &ctx.Agent,
		}); err != nil {
			return nil, err
		}
	}

	resource := target.Resource
	absolute := core.AbsolutePath(target.Canonical)

	typ, err := deps.Reader.Inspect(absolute)
	if err != nil {
		return nil, err
	}

	if err := deps.Permission.Assert(core.PermissionAssertInput{
		SessionID: ctx.SessionID,
		Action:    ReadName,
		Resources: []string{resource},
		Save:      []string{"*"},
		Source:    source,
		Agent:     &ctx.Agent,
	}); err != nil {
		return nil, err
	}

	page := ReadPageInput{Offset: input.Offset, Limit: input.Limit}
	if typ == "directory" {
		return deps.Reader.List(absolute, page)
	}

	content, err := deps.Reader.Read(absolute, resource, page)
	if err != nil {
		return nil, err
	}

	fileContent, ok := content.(core.FileSystemContent)
	if !ok {
		return content, nil
	}

	if readSupportedImageMIMEs[fileContent.MIME] {
		normalized, nerr := deps.Image.Normalize(resource, fileContent)
		if nerr != nil {
			return nil, nerr
		}
		return normalized, nil
	}
	if readSupportedMediaMIMEs[fileContent.MIME] {
		return fileContent, nil
	}
	if fileContent.Encoding == "base64" {
		return nil, &ReadBinaryFileError{Resource: resource}
	}
	return fileContent, nil
}

func readToolErrorMessage(err error, path string) string {
	switch err.(type) {
	case *ReadBinaryFileError,
		*ReadMediaIngestLimitError,
		*core.ImageDecodeError,
		*core.ImageSizeError:
		return err.Error()
	default:
		return "Unable to read " + path
	}
}

func RegisterRead(tools Tools, deps ReadDeps) (func(), error) {
	return tools.Register(map[string]Tool{
		ReadName: MakeRead(deps),
	})
}
