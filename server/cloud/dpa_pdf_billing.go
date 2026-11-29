//go:build billing

package cloud

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"codeberg.org/go-pdf/fpdf"
	"github.com/go-fonts/dejavu/dejavusanscondensed"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"hitkeep/database"
	"hitkeep/jsonapi"
)

//go:embed assets/hitkeep-wordmark-blue.png
var dpaWordmark []byte

var errDPACharacter = errors.New("a character cannot be represented in the agreement")
var dpaGoFont = sync.OnceValues(func() (*sfnt.Font, error) { return sfnt.Parse(goregular.TTF) })
var dpaExtendedFont = sync.OnceValues(func() (*sfnt.Font, error) { return sfnt.Parse(dejavusanscondensed.TTF) })

func dpaSupportsText(f *sfnt.Font, value string) bool {
	for _, r := range value {
		if r == '\n' {
			continue
		}
		glyph, err := f.GlyphIndex(nil, r)
		if err != nil || glyph == 0 || r > 0xffff {
			return false
		}
	}
	return true
}

func renderDPA(a database.DPAAgreement, template *dpaTemplate) ([]byte, error) {
	tr := func(de, en string) string {
		if a.Language == "de" {
			return de
		}
		return en
	}
	terms := template.Terms[a.Language]
	record, err := jsonapi.Marshal(struct {
		Agreement   database.DPAAgreement
		Terms       dpaTerms
		EditionDate string
	}{a, terms, template.EditionDate})
	if err != nil {
		return nil, err
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(record))

	p := fpdf.New("P", "mm", "A4", "")
	p.SetMargins(20, 26, 20)
	p.SetAutoPageBreak(true, 26)
	p.SetCellMargin(0)
	p.SetCatalogSort(true)
	p.SetCreationDate(a.AcceptedAt)
	p.SetModificationDate(a.AcceptedAt)
	title := tr("Auftragsverarbeitungsvertrag", "Data Processing Agreement")
	short := tr("AV-Vertrag", "DPA")
	p.SetTitle(title, true)
	p.SetAuthor("HitKeep", true)
	p.AddUTF8FontFromBytes("Go", "", goregular.TTF)
	p.AddUTF8FontFromBytes("Go", "B", gobold.TTF)
	p.AddUTF8FontFromBytes("Go", "I", goitalic.TTF)
	goFont, err := dpaGoFont()
	if err != nil {
		return nil, err
	}
	extended, err := dpaExtendedFont()
	if err != nil {
		return nil, err
	}
	addedExtended := false
	// Use a second embedded face for names and symbols outside the Go fonts.
	textFont := func(style string, size float64, value string) {
		if dpaSupportsText(goFont, value) {
			p.SetFont("Go", style, size)
			return
		}
		if !dpaSupportsText(extended, value) {
			p.SetError(errDPACharacter)
			return
		}
		if !addedExtended {
			p.AddUTF8FontFromBytes("Extended", "", dejavusanscondensed.TTF)
			addedExtended = true
		}
		p.SetFont("Extended", "", size)
	}
	logo := fpdf.ImageOptions{ImageType: "PNG"}
	p.RegisterImageOptionsReader("wordmark", logo, bytes.NewReader(dpaWordmark))
	ink := func() { p.SetTextColor(15, 23, 42) }
	blue := func() { p.SetTextColor(30, 64, 175) }
	muted := func() { p.SetTextColor(71, 85, 105) }
	p.AliasNbPages("")
	p.SetHeaderFunc(func() {
		p.ImageOptions("wordmark", 156, 8, 34, 0, false, logo, 0, "")
		p.SetDrawColor(203, 213, 225)
		p.Line(20, 22, 190, 22)
		p.SetY(31)
	})
	p.SetFooterFunc(func() {
		p.SetDrawColor(203, 213, 225)
		p.Line(20, 273, 190, 273)
		p.SetXY(20, 275)
		p.SetFont("Go", "", 7.5)
		muted()
		p.CellFormat(170, 6, "HitKeep Cloud", "", 0, "R", false, 0, "")
		p.SetXY(20, 283)
		p.SetFont("Go", "", 7)
		p.SetFillColor(241, 245, 249)
		metadata := short + "   |   Version " + a.Version + "   |   " + tr("Stand", "Edition") + " " + template.EditionDate + "   |   " + tr("Vertraulich", "Confidential")
		p.CellFormat(137, 6, "  "+metadata, "", 0, "L", true, 0, "")
		p.CellFormat(33, 6, fmt.Sprintf("%s %d / {nb}  ", tr("Seite", "Page"), p.PageNo()), "", 0, "R", true, 0, "")
	})
	heading := func(s string) { p.SetFont("Go", "B", 19); ink(); p.MultiCell(170, 9, s, "", "L", false); p.Ln(4) }
	paragraph := func(s string) { p.SetFont("Go", "", 10.5); ink(); p.MultiCell(170, 5.2, s, "", "L", false) }
	ensure := func(height float64) {
		if p.GetY()+height > 270 {
			p.AddPage()
		}
	}
	row := func(key, value string) {
		p.SetFont("Go", "B", 9.3)
		left := p.SplitText(key, 42)
		textFont("", 10, value)
		right := p.SplitText(value, 119)
		height := float64(max(len(left), len(right)))*4.8 + 7
		ensure(height)
		y := p.GetY()
		p.SetFillColor(241, 245, 249)
		p.Rect(20, y, 47, height, "F")
		p.SetDrawColor(203, 213, 225)
		p.Line(20, y+height, 190, y+height)
		p.SetXY(22.5, y+3.5)
		p.SetFont("Go", "B", 9.3)
		muted()
		p.MultiCell(42, 4.8, strings.Join(left, "\n"), "", "L", false)
		p.SetXY(69.5, y+3.5)
		textFont("", 10, value)
		ink()
		p.MultiCell(119, 4.8, strings.Join(right, "\n"), "", "L", false)
		p.SetY(y + height)
	}

	p.AddPage()
	p.SetY(39)
	p.SetFont("Go", "B", 25)
	ink()
	p.MultiCell(170, 12, title, "", "L", false)
	p.SetFont("Go", "", 13)
	muted()
	p.MultiCell(170, 7, tr("gemäß Artikel 28 DSGVO", "under Article 28 GDPR"), "", "L", false)
	p.Ln(14)
	party := func(label, name, detail string) {
		y := p.GetY()
		p.SetLeftMargin(26)
		p.SetX(26)
		p.SetFont("Go", "B", 9)
		blue()
		p.MultiCell(161, 5, label, "", "L", false)
		p.Ln(1)
		textFont("B", 13, name)
		ink()
		p.MultiCell(161, 6, name, "", "L", false)
		textFont("", 10, detail)
		muted()
		p.MultiCell(161, 5, detail, "", "L", false)
		p.SetFillColor(30, 64, 175)
		p.Rect(20, y, 1, p.GetY()-y, "F")
		p.SetLeftMargin(20)
		p.Ln(9)
	}
	party(tr("Auftraggeber", "Controller"), a.CompanyName, a.Street+"\n"+a.PostalCode+" "+a.City+"\n"+a.Country)
	party(tr("Auftragnehmer", "Processor"), terms.ProcessorName, terms.ProcessorDetails)
	textFont("", 10, "✓")
	blue()
	p.SetFillColor(241, 245, 249)
	p.MultiCell(170, 8, tr("  ✓   Elektronisch abgeschlossen gemäß Art. 28 Abs. 9 DSGVO", "  ✓   Electronically concluded under Article 28(9) GDPR"), "", "L", true)
	p.SetFont("Go", "I", 9)
	muted()
	p.MultiCell(170, 6, tr("  Keine handschriftliche Unterschrift erforderlich.", "  No handwritten signature required."), "", "L", true)
	ensure(33)
	p.Ln(9)
	row(tr("Versionsverlauf", "Version history"), a.Version+"   ·   "+template.EditionDate)

	p.AddPage()
	heading(tr("Einleitung", "Introduction"))
	paragraph(terms.Intro)
	p.Ln(7)
	for i, c := range terms.Clauses {
		p.SetFont("Go", "", 10.5)
		ensure(17 + 5.2*float64(len(p.SplitText(c[1], 170))))
		p.SetFont("Go", "B", 12)
		blue()
		p.MultiCell(170, 6, fmt.Sprintf("§ %d   %s", i+1, c[0]), "", "L", false)
		p.Ln(1)
		paragraph(c[1])
		p.Ln(5)
	}
	for _, annex := range terms.Annexes {
		p.AddPage()
		heading(annex.Title)
		for _, r := range annex.Rows {
			row(r[0], r[1])
		}
	}
	p.AddPage()
	heading(tr("Elektronische Abschlussbestätigung", "Electronic acceptance record"))
	paragraph(tr("Der auf dem Deckblatt bezeichnete Auftragnehmer bestätigt den elektronischen Abschluss dieses Vertrags mit dem nachfolgend bezeichneten Auftraggeber.", "The Processor identified on the cover confirms electronic conclusion of this agreement with the Controller identified below."))
	p.Ln(7)
	row(tr("Dokument-ID", "Document ID"), a.ID.String())
	row(tr("Auftraggeber", "Controller"), a.CompanyName+"\n"+a.Street+"\n"+a.PostalCode+" "+a.City+" · "+a.Country)
	row(tr("Ansprechperson", "Contact"), a.ContactName)
	row(tr("Team-ID", "Team ID"), a.TenantID.String())
	row(tr("Annehmendes Konto", "Accepting account"), a.AcceptedByName+"\n"+a.ContactEmail+"\n"+a.AcceptedByUserID.String())
	row(tr("Abschluss (UTC)", "Acceptance (UTC)"), a.AcceptedAt.UTC().Format(time.RFC3339Nano))
	row(tr("Vertragsfassung", "Agreement version"), a.Version+" · "+strings.ToUpper(a.Language)+" · "+a.Region)
	row(tr("SHA-256 · Abschlussdaten und Vertragstext", "SHA-256 · Acceptance data and terms"), fingerprint[:32]+"\n"+fingerprint[32:])
	var buf bytes.Buffer
	err = p.Output(&buf)
	return buf.Bytes(), err
}
