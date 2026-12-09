package glance

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteInternalServerErrorLogsCauseWithoutExposingItToClient(t *testing.T) {
	const (
		logMessage     = "Failed to render test page"
		sensitiveCause = "template failure containing sensitive internal detail"
	)

	var logOutput bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logOutput, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	recorder := httptest.NewRecorder()
	err := errors.New(sensitiveCause)

	writeInternalServerError(recorder, logMessage, err)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf(
			"status = %d, want %d",
			recorder.Code,
			http.StatusInternalServerError,
		)
	}

	body := recorder.Body.String()

	if !strings.Contains(body, "Internal Server Error") {
		t.Fatalf("response body = %q, want generic internal server error", body)
	}

	if strings.Contains(body, sensitiveCause) {
		t.Fatalf("response exposed internal error cause: %q", body)
	}

	logged := logOutput.String()

	if !strings.Contains(logged, `level=ERROR msg="`+logMessage+`"`) {
		t.Fatalf("missing internal server error log: %q", logged)
	}

	if !strings.Contains(logged, `error="`+sensitiveCause+`"`) {
		t.Fatalf("log missing internal error cause: %q", logged)
	}

	if strings.Count(logged, sensitiveCause) != 1 {
		t.Fatalf("internal error cause should appear exactly once in log: %q", logged)
	}
}

func TestTitleToSlug(t *testing.T) {
	tests := []struct {
		name  string
		title string
		want  string
	}{
		{"spaces", "RSS Feeds", "rss-feeds"},
		{"repeated spaces", "RSS   Feeds", "rss-feeds"},
		{"path separator", "RSS / Feeds", "rss-feeds"},
		{"backslash", `Media\Music`, "media-music"},
		{"query separator", "FAQ?", "faq"},
		{"fragment separator", "Week #2", "week-2"},
		{"percent", "100% Uptime", "100-uptime"},
		{"leading and trailing separators", "/ Homelab /", "homelab"},
		{"dots preserved", "Homelab 2.0", "homelab-2.0"},
		{"apostrophes preserved", "Bob\x27s Setup", "bob\x27s-setup"},
		{"only separators", ` / \ ? # % `, ""},
		{"empty", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := titleToSlug(tt.title); got != tt.want {
				t.Errorf("titleToSlug(%q) = %q, want %q", tt.title, got, tt.want)
			}
		})
	}
}

func TestSVGPolylineCoordsFromYValues(t *testing.T) {
	tests := []struct {
		name   string
		values []float64
		want   string
	}{
		{"empty", nil, ""},
		{"single value", []float64{10}, ""},
		{"increasing", []float64{10, 20, 30}, "0.00,49.00 50.00,25.00 100.00,1.00"},
		{"decreasing", []float64{30, 20, 10}, "0.00,1.00 50.00,25.00 100.00,49.00"},
		{"flat positive", []float64{42, 42, 42}, "0.00,25.00 50.00,25.00 100.00,25.00"},
		{"flat zero", []float64{0, 0}, "0.00,25.00 100.00,25.00"},
		{"flat negative", []float64{-5, -5}, "0.00,25.00 100.00,25.00"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := svgPolylineCoordsFromYValues(100, 50, tt.values); got != tt.want {
				t.Errorf("svgPolylineCoordsFromYValues() = %q, want %q", got, tt.want)
			}
		})
	}
}
