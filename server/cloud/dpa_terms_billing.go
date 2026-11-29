//go:build billing

package cloud

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"hitkeep/jsonapi"
)

// The same versioned text is shown before acceptance and typeset in the executed PDF.
type dpaSection struct {
	Title string      `json:"title"`
	Rows  [][2]string `json:"rows"`
}
type dpaTerms struct {
	ProcessorName    string       `json:"processor_name"`
	ProcessorDetails string       `json:"processor_details"`
	Intro            string       `json:"intro"`
	Clauses          [][2]string  `json:"clauses"`
	Annexes          []dpaSection `json:"annexes"`
}

// Each Cloud deployment supplies its own agreement. Saved PDFs are independent of this file.
type dpaTemplate struct {
	Version      string              `json:"version"`
	EditionDate  string              `json:"edition_date"`
	Region       string              `json:"region"`
	Jurisdiction string              `json:"jurisdiction"`
	Terms        map[string]dpaTerms `json:"terms"`
	revision     string
}

func loadDPATemplate(path, region, jurisdiction string) (*dpaTemplate, error) {
	if path == "" || region == "" {
		return nil, errors.New("DPA configuration unavailable")
	}
	file, err := os.Open(path) // #nosec G304 -- operator-configured file path.
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const maxSize = 256 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSize {
		return nil, errors.New("DPA template exceeds size limit")
	}
	var template dpaTemplate
	if err := jsonapi.UnmarshalStrict(data, &template); err != nil {
		return nil, err
	}
	if _, err := time.Parse(time.DateOnly, template.EditionDate); err != nil {
		return nil, errors.New("invalid DPA edition date")
	}
	if strings.TrimSpace(template.Version) == "" || template.Region != region || template.Jurisdiction == "" || template.Jurisdiction != jurisdiction || len(template.Terms) != 2 {
		return nil, errors.New("invalid regional DPA template")
	}
	for _, lang := range []string{"de", "en"} {
		terms := template.Terms[lang]
		if strings.TrimSpace(terms.ProcessorName) == "" || strings.TrimSpace(terms.ProcessorDetails) == "" ||
			strings.TrimSpace(terms.Intro) == "" || !validDPARows(terms.Clauses) || len(terms.Annexes) == 0 {
			return nil, errors.New("incomplete DPA terms")
		}
		for _, annex := range terms.Annexes {
			if strings.TrimSpace(annex.Title) == "" || !validDPARows(annex.Rows) {
				return nil, errors.New("incomplete DPA annex")
			}
		}
	}
	digest := sha256.Sum256(data)
	template.revision = hex.EncodeToString(digest[:])
	return &template, nil
}

func validDPARows(rows [][2]string) bool {
	for _, row := range rows {
		if strings.TrimSpace(row[0]) == "" || strings.TrimSpace(row[1]) == "" {
			return false
		}
	}
	return len(rows) > 0
}
