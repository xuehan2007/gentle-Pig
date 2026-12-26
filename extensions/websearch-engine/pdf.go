package websearch

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/ledongthuc/pdf"
)

// extractPDFText is the local (unpdf-equivalent) PDF text extractor. It caps the number of
// parsed pages at maxPages when positive.
func extractPDFText(data []byte, maxPages int) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("PDF parsing failed: %v", r)
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	total := reader.NumPage()
	if maxPages > 0 && total > maxPages {
		total = maxPages
	}
	var b strings.Builder
	pages := 0
	for i := 1; i <= total; i++ {
		page := reader.Page(i)
		if page.V.IsNull() {
			continue
		}
		pageText, perr := page.GetPlainText(nil)
		if perr != nil {
			continue
		}
		pageText = strings.TrimSpace(pageText)
		if pageText == "" {
			continue
		}
		if pages > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(pageText)
		pages++
	}
	if pages == 0 {
		return "", fmt.Errorf("No extractable text found in PDF")
	}
	return b.String(), nil
}
