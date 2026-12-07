package proxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/textproto"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
)

var errNoTranscriptionDuration = errors.New("the response carries neither usage.seconds nor duration")

// transcriptionNeedsVerboseJson tells whether the proxy has to ask OpenAI for
// verbose_json to learn how long the audio was. Only whisper works that way;
// gpt-transcribe and the gpt-4o transcribe models refuse verbose_json and
// report the duration in usage.
func transcriptionNeedsVerboseJson(model string) bool {
	return strings.HasPrefix(model, "whisper")
}

// transcriptionResponse is the part of a transcription response the proxy
// needs for the cost: usage from the newer models, duration from verbose_json.
type transcriptionResponse struct {
	Duration float64 `json:"duration"`
	Usage    *struct {
		Type    string  `json:"type"`
		Seconds float64 `json:"seconds"`
	} `json:"usage"`
}

// transcriptionSeconds reads the length of the transcribed audio from an
// OpenAI response body. It reports false when the body has neither, as a text
// response does.
func transcriptionSeconds(body []byte) (float64, bool) {
	tr := &transcriptionResponse{}
	if err := json.Unmarshal(body, tr); err != nil {
		return 0, false
	}

	if tr.Usage != nil && tr.Usage.Type == "duration" {
		return tr.Usage.Seconds, true
	}

	if tr.Duration > 0 {
		return tr.Duration, true
	}

	return 0, false
}

// writeAllFieldsToBuffer copies every text field of the client's form, each
// value of a repeated field such as languages[] included, in a stable order.
// A field named in overWrites is sent once, with the given value.
func writeAllFieldsToBuffer(c *gin.Context, writer *multipart.Writer, overWrites map[string]string) error {
	// Makes gin parse the form, so that MultipartForm is filled in.
	c.PostForm("")

	values := map[string][]string{}
	if c.Request.MultipartForm != nil {
		values = c.Request.MultipartForm.Value
	}

	names := make([]string, 0, len(values)+len(overWrites))
	for name := range values {
		names = append(names, name)
	}

	for name := range overWrites {
		if _, ok := values[name]; !ok {
			names = append(names, name)
		}
	}

	sort.Strings(names)

	for _, name := range names {
		if ow, ok := overWrites[name]; ok && len(ow) != 0 {
			if err := writer.WriteField(name, ow); err != nil {
				return err
			}

			continue
		}

		for _, val := range values[name] {
			if len(val) == 0 {
				continue
			}

			if err := writer.WriteField(name, val); err != nil {
				return err
			}
		}
	}

	return nil
}

var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"")

// createFormFile is multipart.Writer.CreateFormFile that keeps the content type
// the client gave the file instead of application/octet-stream.
func createFormFile(writer *multipart.Writer, field string, file *multipart.FileHeader) (io.Writer, error) {
	contentType := file.Header.Get("Content-Type")
	if len(contentType) == 0 {
		contentType = "application/octet-stream"
	}

	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, quoteEscaper.Replace(field), quoteEscaper.Replace(file.Filename)))
	h.Set("Content-Type", contentType)

	return writer.CreatePart(h)
}
