package msg_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/adrianliechti/go-extract/internal/msg"
)

func TestConvertSyntheticMSG(t *testing.T) {
	// Fixed output of the original synthetic v3 fixture writer. This exercises
	// the mini stream, two child storages and both fixed and Unicode properties.
	data, err := os.ReadFile("testdata/outlook.msg")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	m, err := msg.ConvertMSG(data, msg.Options{
		AttachmentDir:    filepath.Join(dir, "files"),
		AttachmentPrefix: "assets/mail",
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Format != msg.FormatMSG || m.Subject != "Outlook HTML message" {
		t.Fatalf("message = format %v, subject %q", m.Format, m.Subject)
	}
	if m.From.Address != "alice@example.com" || len(m.To) != 1 || m.To[0].Address != "bob@example.com" {
		t.Fatalf("addresses = from %#v, to %#v", m.From, m.To)
	}
	if m.Date.UTC() != time.Date(2026, 8, 24, 8, 15, 0, 0, time.UTC) {
		t.Fatalf("Date = %v", m.Date)
	}
	if !strings.Contains(m.BodyMarkdown, "**rich HTML**") || !strings.Contains(m.BodyMarkdown, "assets/mail/chart.png") {
		t.Fatalf("HTML Markdown =\n%s", m.BodyMarkdown)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].ContentType != "image/png" || !m.Attachments[0].Inline {
		t.Fatalf("Attachments = %#v", m.Attachments)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "files", "chart.png")); err != nil || string(data) != "png-data" {
		t.Fatalf("written attachment = %q, %v", data, err)
	}
}
