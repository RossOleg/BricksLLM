package proxy

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bricks-cloud/bricksllm/internal/util"
	"github.com/gin-gonic/gin"
	goopenai "github.com/sashabaranov/go-openai"
	"go.uber.org/zap"
)

type perMinuteEstimator struct {
	estimator
	prices map[string]float64
}

func (e perMinuteEstimator) EstimateTranscriptionCost(secs float64, model string) (float64, error) {
	return secs / 60 * e.prices[model], nil
}

// fakeOpenAi answers every request with body and keeps what it was sent.
type fakeOpenAi struct {
	body        string
	contentType string
	fields      map[string][]string
	fileType    string
}

func (f *fakeOpenAi) RoundTrip(req *http.Request) (*http.Response, error) {
	_, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}

	form, err := multipart.NewReader(req.Body, params["boundary"]).ReadForm(1 << 20)
	if err != nil {
		return nil, err
	}

	f.fields = form.Value
	if files := form.File["file"]; len(files) == 1 {
		f.fileType = files[0].Header.Get("Content-Type")
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{f.contentType}},
		Body:       io.NopCloser(bytes.NewBufferString(f.body)),
		Request:    req,
	}, nil
}

func sendTranscription(t *testing.T, upstream *fakeOpenAi, fields [][2]string) (*httptest.ResponseRecorder, float64) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, f := range fields {
		if err := w.WriteField(f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}

	h := make(map[string][]string)
	h["Content-Disposition"] = []string{`form-data; name="file"; filename="audio.ogg"`}
	h["Content-Type"] = []string{"audio/ogg"}
	part, err := w.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	part.Write([]byte("OggS"))
	w.Close()

	e := perMinuteEstimator{prices: map[string]float64{"whisper-1": 0.006, "gpt-transcribe": 0.0045}}

	var cost float64
	router := gin.New()
	router.POST("/api/providers/openai/v1/audio/transcriptions", func(c *gin.Context) {
		c.Set("requestTimeout", time.Minute)
		util.SetLogToCtx(c, zap.NewNop())
		c.Next()
		cost = c.GetFloat64("costInUsd")
	}, getTranscriptionsHandler(false, http.Client{Transport: upstream}, e))

	req := httptest.NewRequest(http.MethodPost, "/api/providers/openai/v1/audio/transcriptions", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec, cost
}

func TestTranscriptionGptTranscribeKeepsFormatAndFields(t *testing.T) {
	const answer = `{"text":"привет","languages":["ru"],"usage":{"type":"duration","seconds":155}}`
	upstream := &fakeOpenAi{body: answer, contentType: "application/json"}

	rec, cost := sendTranscription(t, upstream, [][2]string{
		{"model", "gpt-transcribe"},
		{"response_format", "json"},
		{"languages[]", "ru"},
		{"languages[]", "en"},
		{"prompt", "хвост"},
	})

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}

	if got := upstream.fields["response_format"]; len(got) != 1 || got[0] != "json" {
		t.Errorf("response_format sent to openai: %v", got)
	}

	if got := upstream.fields["languages[]"]; len(got) != 2 || got[0] != "ru" || got[1] != "en" {
		t.Errorf("languages[] sent to openai: %v", got)
	}

	if got := upstream.fields["prompt"]; len(got) != 1 || got[0] != "хвост" {
		t.Errorf("prompt sent to openai: %v", got)
	}

	if upstream.fileType != "audio/ogg" {
		t.Errorf("file content type sent to openai: %q", upstream.fileType)
	}

	if rec.Body.String() != answer {
		t.Errorf("body changed on the way back: %s", rec.Body.String())
	}

	if want := 155.0 / 60 * 0.0045; cost != want {
		t.Errorf("cost %v, want %v", cost, want)
	}
}

func TestTranscriptionWhisperStillUsesVerboseJson(t *testing.T) {
	upstream := &fakeOpenAi{
		body:        `{"task":"transcribe","language":"russian","duration":30,"text":"привет","segments":[]}`,
		contentType: "application/json",
	}

	rec, cost := sendTranscription(t, upstream, [][2]string{
		{"model", "whisper-1"},
		{"response_format", "json"},
		{"language", "ru"},
	})

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}

	if got := upstream.fields["response_format"]; len(got) != 1 || got[0] != "verbose_json" {
		t.Errorf("response_format sent to openai: %v", got)
	}

	if got := upstream.fields["language"]; len(got) != 1 || got[0] != "ru" {
		t.Errorf("language sent to openai: %v", got)
	}

	ar := &goopenai.AudioResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), ar); err != nil || ar.Text != "привет" || ar.Duration != 0 {
		t.Errorf("json body for whisper: %s", rec.Body.String())
	}

	if want := 0.5 * 0.006; cost != want {
		t.Errorf("cost %v, want %v", cost, want)
	}
}
