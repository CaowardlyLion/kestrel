package memory

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
)

// ExtractOfficeText extracts plain text from pure-Go-readable Office and ODF
// documents (.docx, .xlsx, .pptx, .odt, .ods, .odp) using archive/zip and
// encoding/xml with zero external dependencies.
func ExtractOfficeText(ext string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("office: empty input")
	}

	normExt := strings.ToLower(strings.TrimSpace(ext))
	if normExt != "" && !strings.HasPrefix(normExt, ".") {
		normExt = "." + normExt
	}

	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("office: open zip: %w", err)
	}

	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		files[f.Name] = f
	}

	switch normExt {
	case ".docx":
		return extractDocx(files)
	case ".xlsx":
		return extractXlsx(files, zr.File)
	case ".pptx":
		return extractPptx(zr.File)
	case ".odt", ".ods", ".odp":
		return extractODF(files)
	default:
		return "", fmt.Errorf("office: unsupported extension %q", ext)
	}
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

func extractDocx(files map[string]*zip.File) (string, error) {
	docFile, ok := files["word/document.xml"]
	if !ok {
		return "", errors.New("office: missing word/document.xml")
	}
	raw, err := readZipFile(docFile)
	if err != nil {
		return "", fmt.Errorf("office: read word/document.xml: %w", err)
	}
	return extractXMLParagraphs(raw, map[string]bool{"t": true}, map[string]bool{"p": true}, map[string]bool{"tab": true}, map[string]bool{"br": true, "cr": true})
}

func extractPptx(allFiles []*zip.File) (string, error) {
	var slideFiles []*zip.File
	for _, f := range allFiles {
		if strings.HasPrefix(f.Name, "ppt/slides/slide") && strings.HasSuffix(f.Name, ".xml") {
			slideFiles = append(slideFiles, f)
		}
	}
	if len(slideFiles) == 0 {
		return "", errors.New("office: missing ppt/slides/slide*.xml")
	}
	sortZipFilesNaturally(slideFiles)

	var slides []string
	for _, sf := range slideFiles {
		raw, err := readZipFile(sf)
		if err != nil {
			return "", fmt.Errorf("office: read %s: %w", sf.Name, err)
		}
		txt, err := extractXMLParagraphs(raw, map[string]bool{"t": true}, map[string]bool{"p": true}, map[string]bool{"tab": true}, map[string]bool{"br": true})
		if err != nil {
			return "", fmt.Errorf("office: parse %s: %w", sf.Name, err)
		}
		if txt != "" {
			slides = append(slides, txt)
		}
	}
	return strings.Join(slides, "\n\n"), nil
}

func extractODF(files map[string]*zip.File) (string, error) {
	contentFile, ok := files["content.xml"]
	if !ok {
		return "", errors.New("office: missing content.xml")
	}
	raw, err := readZipFile(contentFile)
	if err != nil {
		return "", fmt.Errorf("office: read content.xml: %w", err)
	}

	dec := xml.NewDecoder(bytes.NewReader(raw))
	var out strings.Builder
	var inText bool

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("office: parse content.xml: %w", err)
		}

		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p", "h", "table-row":
				inText = true
			case "tab":
				if inText {
					out.WriteByte('\t')
				}
			case "line-break":
				if inText {
					out.WriteByte('\n')
				}
			case "s":
				if inText {
					out.WriteByte(' ')
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p", "h", "table-row":
				if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
					out.WriteByte('\n')
				}
				inText = false
			case "table-cell":
				if out.Len() > 0 && !strings.HasSuffix(out.String(), "\t") && !strings.HasSuffix(out.String(), "\n") {
					out.WriteByte('\t')
				}
			}
		case xml.CharData:
			if inText {
				out.Write(t)
			}
		}
	}
	return strings.TrimSpace(out.String()), nil
}

func extractXlsx(files map[string]*zip.File, allFiles []*zip.File) (string, error) {
	var shared []string
	if ssFile, ok := files["xl/sharedStrings.xml"]; ok {
		raw, err := readZipFile(ssFile)
		if err != nil {
			return "", fmt.Errorf("office: read xl/sharedStrings.xml: %w", err)
		}
		shared, err = parseSharedStrings(raw)
		if err != nil {
			return "", fmt.Errorf("office: parse xl/sharedStrings.xml: %w", err)
		}
	}

	var sheetFiles []*zip.File
	for _, f := range allFiles {
		if strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml") {
			sheetFiles = append(sheetFiles, f)
		}
	}
	if len(sheetFiles) == 0 {
		return "", errors.New("office: missing xl/worksheets/sheet*.xml")
	}
	sortZipFilesNaturally(sheetFiles)

	var sheets []string
	for _, sf := range sheetFiles {
		raw, err := readZipFile(sf)
		if err != nil {
			return "", fmt.Errorf("office: read %s: %w", sf.Name, err)
		}
		txt, err := parseXlsxSheet(raw, shared)
		if err != nil {
			return "", fmt.Errorf("office: parse %s: %w", sf.Name, err)
		}
		if txt != "" {
			sheets = append(sheets, txt)
		}
	}
	return strings.Join(sheets, "\n\n"), nil
}

func parseSharedStrings(raw []byte) ([]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var result []string
	var inSI, inT bool
	var cur strings.Builder

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				if inSI {
					inT = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "si":
				result = append(result, cur.String())
				inSI = false
			}
		case xml.CharData:
			if inSI && inT {
				cur.Write(t)
			}
		}
	}
	return result, nil
}

func parseXlsxSheet(raw []byte, shared []string) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var rows []string
	var curRow []string
	var inRow, inCell, inVal, inInlineT bool
	var cellType string
	var cellBuf strings.Builder

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				inRow = true
				curRow = nil
			case "c":
				if inRow {
					inCell = true
					cellType = ""
					cellBuf.Reset()
					for _, attr := range t.Attr {
						if attr.Name.Local == "t" {
							cellType = attr.Value
							break
						}
					}
				}
			case "v":
				if inCell {
					inVal = true
				}
			case "t":
				if inCell && cellType == "inlineStr" {
					inInlineT = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inVal = false
			case "t":
				inInlineT = false
			case "c":
				if inCell {
					val := strings.TrimSpace(cellBuf.String())
					if cellType == "s" && val != "" {
						if idx, convErr := strconv.Atoi(val); convErr == nil && idx >= 0 && idx < len(shared) {
							val = shared[idx]
						}
					}
					if val != "" {
						curRow = append(curRow, val)
					}
					inCell = false
				}
			case "row":
				if inRow && len(curRow) > 0 {
					rows = append(rows, strings.Join(curRow, "\t"))
				}
				inRow = false
			}
		case xml.CharData:
			if inCell && (inVal || inInlineT) {
				cellBuf.Write(t)
			}
		}
	}
	return strings.Join(rows, "\n"), nil
}

func extractXMLParagraphs(raw []byte, textTags, paraTags, tabTags, brTags map[string]bool) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var paras []string
	var cur strings.Builder
	var inText bool

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			local := t.Name.Local
			if paraTags[local] {
				cur.Reset()
			} else if textTags[local] {
				inText = true
			} else if tabTags[local] {
				cur.WriteByte('\t')
			} else if brTags[local] {
				cur.WriteByte('\n')
			}
		case xml.EndElement:
			local := t.Name.Local
			if textTags[local] {
				inText = false
			} else if paraTags[local] {
				if line := strings.TrimSpace(cur.String()); line != "" {
					paras = append(paras, line)
				}
				cur.Reset()
			}
		case xml.CharData:
			if inText {
				cur.Write(t)
			}
		}
	}
	if line := strings.TrimSpace(cur.String()); line != "" {
		paras = append(paras, line)
	}
	return strings.Join(paras, "\n"), nil
}

func sortZipFilesNaturally(files []*zip.File) {
	sort.Slice(files, func(i, j int) bool {
		ni, okI := extractTrailingNumber(files[i].Name)
		nj, okJ := extractTrailingNumber(files[j].Name)
		if okI && okJ && ni != nj {
			return ni < nj
		}
		return files[i].Name < files[j].Name
	})
}

func extractTrailingNumber(name string) (int, bool) {
	base := strings.TrimSuffix(path.Base(name), path.Ext(name))
	end := len(base)
	start := end
	for start > 0 && base[start-1] >= '0' && base[start-1] <= '9' {
		start--
	}
	if start == end {
		return 0, false
	}
	n, err := strconv.Atoi(base[start:end])
	if err != nil {
		return 0, false
	}
	return n, true
}
