package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jiaweisky/go-agent-sdk/pkg/core"
	"github.com/jiaweisky/go-agent-sdk/pkg/schema"
)

// attachMIMEs maps a file extension to an image MIME the protocols accept.
var attachMIMEs = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
}

// attachmentImageConfig keeps a pasted screenshot below vision-token and
// request-size limits. The SDK does not resize attachments on its own.
var attachmentImageConfig = core.ImageConfig{
	AutoResize:     true,
	MaxWidth:       1600,
	MaxHeight:      1600,
	MaxBase64Bytes: 2 * 1024 * 1024,
}

// attachCommand handles "/attach <path>" (queue an image for the next message),
// "/attach" (list) and "/attach clear".
func (c *chat) attachCommand(input string) {
	args := commandFields(input, "/attach")
	switch {
	case len(args) == 0:
		c.writeAttachments()
	case len(args) == 1 && args[0] == "clear":
		c.attachMu.Lock()
		c.attachments = nil
		c.attachMu.Unlock()
		c.console.write("cleared attachments\n")
	case len(args) == 1:
		c.addAttachment(args[0])
	default:
		c.console.write("usage: /attach <path> | /attach clear\n")
	}
}

// addAttachment reads an image and queues it for the next message.
func (c *chat) addAttachment(path string) {
	resolved := expandPath(path)
	attachment, err := readAttachment(resolved)
	if err != nil {
		c.console.write(fmt.Sprintf("%s%v%s\n", yellow, err, reset))
		return
	}
	c.attachMu.Lock()
	c.attachments = append(c.attachments, attachment)
	c.nextImage++
	imageID := c.nextImage
	c.attachMu.Unlock()
	c.console.write(fmt.Sprintf("[Image #%d] attached %s%s%s (%s); sent with your next message\n",
		imageID, cyan, filepath.Base(resolved), reset, attachment.Mime))
}

// pasteCommand handles "/paste": read the clipboard once and report when it is
// empty.
func (c *chat) pasteCommand() {
	if !c.pasteFromClipboard() {
		c.console.write("clipboard has no image or text\n")
	}
}

// pasteFromClipboard handles Ctrl+V and empty bracketed pastes. An image takes
// precedence; otherwise text is inserted into the active editor or steering
// draft.
func (c *chat) pasteFromClipboard() bool {
	path, err := readClipboardImage()
	if err == nil {
		path = c.persistClipboardImage(path)
		c.addAttachment(path)
		return true
	}
	if !errors.Is(err, errNoClipboardImage) {
		c.console.write(fmt.Sprintf("%sclipboard image: %v%s\n", yellow, err, reset))
		return false
	}

	text, err := readClipboardText()
	if err != nil || text == "" {
		return false
	}
	c.console.pasteText(text)
	return true
}

// persistClipboardImage copies a clipboard temp file into the workspace so a
// model that cannot receive the inline attachment can still read the path. It
// returns the original path when persistence is unavailable.
func (c *chat) persistClipboardImage(path string) string {
	if c.dataRoot == "" {
		return path
	}
	dir := filepath.Join(c.dataRoot, "clipboard")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return path
	}
	target := filepath.Join(dir, filepath.Base(path))
	data, err := os.ReadFile(path)
	if err != nil {
		return path
	}
	if err := os.WriteFile(target, data, 0o600); err != nil {
		return path
	}
	_ = os.Remove(path)
	return target
}

// writeAttachments lists the queued attachments.
func (c *chat) writeAttachments() {
	c.attachMu.Lock()
	attachments := append([]schema.PromptFileAttachment(nil), c.attachments...)
	c.attachMu.Unlock()

	if len(attachments) == 0 {
		c.console.write("(no attachments; /attach <path>)\n")
		return
	}
	c.console.write(fmt.Sprintf("%sAttachments (%d):%s\n", bold, len(attachments), reset))
	for _, attachment := range attachments {
		name := "(unnamed)"
		if attachment.Name != nil {
			name = *attachment.Name
		}
		c.console.write(fmt.Sprintf("  %s%s%s — %s\n", cyan, name, reset, attachment.Mime))
	}
}

// takeAttachments returns and clears the queued attachments, so they are sent
// once with the next message.
func (c *chat) takeAttachments() []schema.PromptFileAttachment {
	c.attachMu.Lock()
	defer c.attachMu.Unlock()

	files := c.attachments
	c.attachments = nil
	return files
}

// readAttachment reads an image file into a PromptFileAttachment whose URI is a
// base64 data URL: the SDK sends the URI as the media bytes and does not read
// from a path.
func readAttachment(path string) (schema.PromptFileAttachment, error) {
	extension := strings.ToLower(filepath.Ext(path))
	mime, ok := attachMIMEs[extension]
	if !ok {
		return schema.PromptFileAttachment{}, fmt.Errorf("unsupported image type %q (use png, jpeg, gif or webp)", extension)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return schema.PromptFileAttachment{}, err
	}
	name := filepath.Base(path)
	content := core.FileSystemContent{
		URI:      "file:///" + filepath.ToSlash(path),
		Name:     &name,
		Content:  base64.StdEncoding.EncodeToString(data),
		Encoding: "base64",
		MIME:     mime,
	}
	normalized, err := core.NewImage(attachmentImageConfig).Normalize(path, content)
	if err != nil {
		return schema.PromptFileAttachment{}, fmt.Errorf("prepare %s: %w", name, err)
	}
	return schema.PromptFileAttachment{
		URI:  "data:" + normalized.MIME + ";base64," + normalized.Content,
		Mime: normalized.MIME,
		Name: &name,
	}, nil
}
