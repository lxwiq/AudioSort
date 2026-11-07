package output

import (
	"context"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"strings"

	"audiosort/pkg/models"
)

// OPFFileName is the name of the OPF sidecar written next to each book.
const OPFFileName = "metadata.opf"

const (
	opfNamespace = "http://www.idpf.org/2007/opf"
	dcNamespace  = "http://purl.org/dc/elements/1.1/"

	// MARC relator codes used in opf:role (what AudiobookShelf and Calibre read).
	roleAuthor   = "aut"
	roleNarrator = "nrt"

	opfIdentifierID = "BookId"
)

// OPFWriter writes metadata.opf files (OPF 2.0 package metadata with Dublin
// Core elements), the sidecar format AudiobookShelf reads.
type OPFWriter struct {
	basePath string

	// SkipExisting leaves an existing metadata.opf untouched instead of
	// replacing it. It mirrors the skip_existing config setting.
	SkipExisting bool
}

// NewOPFWriter creates a new OPF metadata writer
func NewOPFWriter(basePath string) *OPFWriter {
	return &OPFWriter{basePath: basePath}
}

// OPFPackage is the root <package> element of an OPF document.
type OPFPackage struct {
	XMLName          xml.Name    `xml:"package"`
	Version          string      `xml:"version,attr"`
	Xmlns            string      `xml:"xmlns,attr"`
	UniqueIdentifier string      `xml:"unique-identifier,attr,omitempty"`
	Metadata         OPFMetadata `xml:"metadata"`
}

// OPFMetadata is the <metadata> element. Element names carry their namespace
// prefix literally; the matching xmlns:dc / xmlns:opf declarations are set on
// this element.
type OPFMetadata struct {
	XMLName     xml.Name        `xml:"metadata"`
	XmlnsDC     string          `xml:"xmlns:dc,attr"`
	XmlnsOPF    string          `xml:"xmlns:opf,attr,omitempty"`
	Title       string          `xml:"dc:title"`
	Creators    []OPFCreator    `xml:"dc:creator,omitempty"`
	Description string          `xml:"dc:description,omitempty"`
	Language    string          `xml:"dc:language,omitempty"`
	Publisher   string          `xml:"dc:publisher,omitempty"`
	Date        string          `xml:"dc:date,omitempty"`
	Identifiers []OPFIdentifier `xml:"dc:identifier,omitempty"`
	Subject     []string        `xml:"dc:subject,omitempty"`
	Meta        []OPFMeta       `xml:"meta,omitempty"`
}

// OPFCreator is a <dc:creator> element. Role is a MARC relator code such as
// "aut" (author) or "nrt" (narrator).
type OPFCreator struct {
	Role string `xml:"opf:role,attr,omitempty"`
	Name string `xml:",chardata"`
}

// OPFIdentifier is a <dc:identifier> element, e.g. scheme "ISBN" or "ASIN".
type OPFIdentifier struct {
	ID     string `xml:"id,attr,omitempty"`
	Scheme string `xml:"opf:scheme,attr,omitempty"`
	Value  string `xml:",chardata"`
}

// OPFMeta is a <meta name="..." content="..."/> element.
type OPFMeta struct {
	Name    string `xml:"name,attr"`
	Content string `xml:"content,attr"`
}

// Write generates and writes an OPF metadata file
func (w *OPFWriter) Write(ctx context.Context, book *models.Audiobook, destPath string) error {
	// Check context
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	// Validate input
	if book == nil || book.Metadata == nil {
		return fmt.Errorf("book or metadata is nil")
	}

	content, err := buildOPF(book.Metadata)
	if err != nil {
		return err
	}

	dir, err := targetDir(w.basePath, destPath)
	if err != nil {
		return err
	}

	opfPath := filepath.Join(dir, OPFFileName)
	if w.SkipExisting && fileExists(opfPath) {
		return nil
	}

	if err := writeFileAtomic(opfPath, content, sidecarPerm); err != nil {
		return fmt.Errorf("failed to write OPF file: %w", err)
	}

	return nil
}

// buildOPF renders metadata as a complete OPF document (XML declaration
// included). Every value is reduced to characters that are legal in XML 1.0
// and escaped by encoding/xml, so arbitrary metadata yields well-formed XML.
func buildOPF(metadata *models.BookMetadata) ([]byte, error) {
	opf := OPFPackage{
		Version: "2.0",
		Xmlns:   opfNamespace,
		Metadata: OPFMetadata{
			XmlnsDC:     dcNamespace,
			XmlnsOPF:    opfNamespace,
			Title:       xmlSafe(metadata.Title),
			Description: xmlSafe(metadata.Summary),
			Language:    xmlSafe(metadata.Language),
			Publisher:   xmlSafe(metadata.Publisher),
			Date:        xmlSafe(metadata.PublishYear),
		},
	}

	// One dc:creator per person, tagged with its role: AudiobookShelf only
	// reads creators that carry opf:role="aut" / "nrt".
	for _, author := range nonBlank(metadata.Authors) {
		opf.Metadata.Creators = append(opf.Metadata.Creators, OPFCreator{Role: roleAuthor, Name: author})
	}
	narrators := nonBlank(metadata.Narrators)
	for _, narrator := range narrators {
		opf.Metadata.Creators = append(opf.Metadata.Creators, OPFCreator{Role: roleNarrator, Name: narrator})
	}

	if isbn := xmlSafe(strings.TrimSpace(metadata.ISBN)); isbn != "" {
		opf.Metadata.Identifiers = append(opf.Metadata.Identifiers, OPFIdentifier{Scheme: "ISBN", Value: isbn})
	}
	if asin := xmlSafe(strings.TrimSpace(metadata.ASIN)); asin != "" {
		opf.Metadata.Identifiers = append(opf.Metadata.Identifiers, OPFIdentifier{Scheme: "ASIN", Value: asin})
	}
	if len(opf.Metadata.Identifiers) > 0 {
		// OPF requires unique-identifier to reference a dc:identifier id.
		opf.Metadata.Identifiers[0].ID = opfIdentifierID
		opf.UniqueIdentifier = opfIdentifierID
	}

	opf.Metadata.Subject = nonBlank(metadata.Genres)

	var metaTags []OPFMeta
	if series := xmlSafe(metadata.Series); series != "" {
		metaTags = append(metaTags, OPFMeta{Name: "calibre:series", Content: series})
	}
	if position := xmlSafe(metadata.SeriesPosition); position != "" {
		metaTags = append(metaTags, OPFMeta{Name: "calibre:series_index", Content: position})
	}
	if len(narrators) > 0 {
		// Kept for readers of earlier AudioSort output; the dc:creator
		// elements above are the standard representation.
		metaTags = append(metaTags, OPFMeta{Name: "calibre:narrators", Content: strings.Join(narrators, ", ")})
	}
	opf.Metadata.Meta = metaTags

	output, err := xml.MarshalIndent(opf, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to marshal OPF: %w", err)
	}

	content := make([]byte, 0, len(xml.Header)+len(output)+1)
	content = append(content, xml.Header...)
	content = append(content, output...)
	content = append(content, '\n')
	return content, nil
}

// nonBlank returns the XML-safe, trimmed, non-empty values of in.
func nonBlank(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(xmlSafe(s)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// xmlSafe drops runes that cannot appear in an XML 1.0 document (C0 control
// characters other than tab/newline/carriage return, surrogates, U+FFFE and
// U+FFFF). encoding/xml would otherwise replace them with U+FFFD.
func xmlSafe(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return r
		case r < 0x20:
			return -1
		case r >= 0xD800 && r <= 0xDFFF:
			return -1
		case r == 0xFFFE || r == 0xFFFF:
			return -1
		}
		return r
	}, s)
}
