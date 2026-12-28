package memory

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

const maxPDFStreamDecompressed = 16 << 20 // 16 MB safety cap per stream

// ExtractPDFText extracts readable text from uncompressed and /FlateDecode
// PDF content streams using pure Go stdlib. Returns an empty string if the
// PDF contains no extractable text (e.g. scanned/image-only).
func ExtractPDFText(data []byte) (string, error) {
	headerLimit := len(data)
	if headerLimit > 1024 {
		headerLimit = 1024
	}
	if !bytes.Contains(data[:headerLimit], []byte("%PDF-")) {
		return "", fmt.Errorf("not a PDF document")
	}

	var out strings.Builder
	pos := 0
	for pos < len(data) {
		idx := bytes.Index(data[pos:], []byte("stream"))
		if idx == -1 {
			break
		}
		streamKwPos := pos + idx

		// Ensure "stream" is a standalone keyword (not "endstream" or part of an identifier).
		if streamKwPos > 0 && isPDFIdentChar(data[streamKwPos-1]) {
			pos = streamKwPos + len("stream")
			continue
		}
		afterKw := streamKwPos + len("stream")
		if afterKw >= len(data) || (data[afterKw] != '\r' && data[afterKw] != '\n') {
			pos = afterKw
			continue
		}

		// Advance past the single EOL after "stream" (\r\n, \n, or \r).
		streamStart := afterKw
		if data[streamStart] == '\r' && streamStart+1 < len(data) && data[streamStart+1] == '\n' {
			streamStart += 2
		} else {
			streamStart++
		}

		endIdx := bytes.Index(data[streamStart:], []byte("endstream"))
		if endIdx == -1 {
			break
		}
		streamEnd := streamStart + endIdx
		rawStream := trimTrailingStreamEOL(data[streamStart:streamEnd])

		dict := findPrecedingDict(data, streamKwPos)
		pos = streamStart + endIdx + len("endstream")

		if isImageOrBinaryFilter(dict) {
			continue
		}

		streamBytes := rawStream
		if bytes.Contains(dict, []byte("/FlateDecode")) {
			decompressed, err := inflateZlib(rawStream)
			if err != nil {
				continue
			}
			streamBytes = decompressed
		} else if bytes.Contains(dict, []byte("/Filter")) {
			// Unsupported filter (e.g. ASCIIHexDecode/LZWDecode); skip safely.
			continue
		}

		if text := extractTextFromContentStream(streamBytes); text != "" {
			if out.Len() > 0 {
				out.WriteByte('\n')
			}
			out.WriteString(text)
		}
	}

	return cleanExtractedPDFText(out.String()), nil
}

func isPDFIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func trimTrailingStreamEOL(b []byte) []byte {
	if bytes.HasSuffix(b, []byte("\r\n")) {
		return b[:len(b)-2]
	}
	if len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		return b[:len(b)-1]
	}
	return b
}

func findPrecedingDict(data []byte, streamKwPos int) []byte {
	searchStart := streamKwPos - 2048
	if searchStart < 0 {
		searchStart = 0
	}
	window := data[searchStart:streamKwPos]
	dictStart := bytes.LastIndex(window, []byte("<<"))
	dictEnd := bytes.LastIndex(window, []byte(">>"))
	if dictStart == -1 || dictEnd == -1 || dictEnd < dictStart {
		return nil
	}
	return window[dictStart : dictEnd+2]
}

func isImageOrBinaryFilter(dict []byte) bool {
	for _, f := range [][]byte{
		[]byte("/DCTDecode"),
		[]byte("/JPXDecode"),
		[]byte("/CCITTFaxDecode"),
		[]byte("/JBIG2Decode"),
		[]byte("/Image"),
	} {
		if bytes.Contains(dict, f) {
			return true
		}
	}
	return false
}

func inflateZlib(raw []byte) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(io.LimitReader(r, maxPDFStreamDecompressed))
}

type pdfOperandKind int

const (
	opString pdfOperandKind = iota
	opArray
	opNumber
	opOther
)

type pdfOperand struct {
	kind   pdfOperandKind
	str    string
	num    float64
	array  []pdfOperand
}

func extractTextFromContentStream(stream []byte) string {
	var out strings.Builder
	var stack []pdfOperand
	inText := false
	i := 0
	n := len(stream)

	appendText := func(s string) {
		if s == "" {
			return
		}
		out.WriteString(s)
	}

	for i < n {
		b := stream[i]
		if isPDFWhitespace(b) {
			i++
			continue
		}
		// Comment
		if b == '%' {
			for i < n && stream[i] != '\n' && stream[i] != '\r' {
				i++
			}
			continue
		}
		// Literal string (...)
		if b == '(' {
			s, next := parsePDFLiteralString(stream, i)
			i = next
			if inText {
				stack = append(stack, pdfOperand{kind: opString, str: s})
			}
			continue
		}
		// Dict << ... >> or Hex string <...>
		if b == '<' {
			if i+1 < n && stream[i+1] == '<' {
				i += 2
				continue
			}
			s, next := parsePDFHexString(stream, i)
			i = next
			if inText {
				stack = append(stack, pdfOperand{kind: opString, str: s})
			}
			continue
		}
		if b == '>' {
			if i+1 < n && stream[i+1] == '>' {
				i += 2
			} else {
				i++
			}
			continue
		}
		// Array [...]
		if b == '[' {
			arr, next := parsePDFArray(stream, i)
			i = next
			if inText {
				stack = append(stack, pdfOperand{kind: opArray, array: arr})
			}
			continue
		}
		// Name /...
		if b == '/' {
			i++
			for i < n && !isPDFDelimiter(stream[i]) && !isPDFWhitespace(stream[i]) {
				i++
			}
			if inText {
				stack = append(stack, pdfOperand{kind: opOther})
			}
			continue
		}

		// Token (number or operator)
		start := i
		for i < n && !isPDFDelimiter(stream[i]) && !isPDFWhitespace(stream[i]) {
			i++
		}
		tok := string(stream[start:i])

		if num, err := strconv.ParseFloat(tok, 64); err == nil {
			if inText {
				stack = append(stack, pdfOperand{kind: opNumber, num: num})
			}
			continue
		}

		switch tok {
		case "BT":
			inText = true
			stack = stack[:0]
		case "ET":
			if inText && out.Len() > 0 {
				s := out.String()
				if s[len(s)-1] != '\n' {
					out.WriteByte('\n')
				}
			}
			inText = false
			stack = stack[:0]
		case "Tj":
			if inText && len(stack) >= 1 && stack[len(stack)-1].kind == opString {
				appendText(stack[len(stack)-1].str)
			}
			stack = stack[:0]
		case "TJ":
			if inText && len(stack) >= 1 && stack[len(stack)-1].kind == opArray {
				for _, item := range stack[len(stack)-1].array {
					switch item.kind {
					case opString:
						appendText(item.str)
					case opNumber:
						if item.num < -120 {
							s := out.String()
							if len(s) > 0 && s[len(s)-1] != ' ' && s[len(s)-1] != '\n' {
								out.WriteByte(' ')
							}
						}
					}
				}
			}
			stack = stack[:0]
		case "'", `"`:
			if inText && len(stack) >= 1 && stack[len(stack)-1].kind == opString {
				if out.Len() > 0 {
					out.WriteByte('\n')
				}
				appendText(stack[len(stack)-1].str)
			}
			stack = stack[:0]
		case "T*":
			if inText && out.Len() > 0 {
				s := out.String()
				if s[len(s)-1] != '\n' {
					out.WriteByte('\n')
				}
			}
			stack = stack[:0]
		case "Td", "TD":
			if inText && len(stack) >= 2 {
				ty := stack[len(stack)-1].num
				tx := stack[len(stack)-2].num
				s := out.String()
				if len(s) > 0 && s[len(s)-1] != '\n' {
					if ty != 0 {
						out.WriteByte('\n')
					} else if tx > 0 && s[len(s)-1] != ' ' {
						out.WriteByte(' ')
					}
				}
			}
			stack = stack[:0]
		default:
			stack = stack[:0]
		}
	}

	return out.String()
}

func isPDFWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == 0
}

func isPDFDelimiter(b byte) bool {
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	default:
		return false
	}
}

func parsePDFLiteralString(stream []byte, start int) (string, int) {
	var buf []byte
	i := start + 1 // skip '('
	depth := 1
	n := len(stream)

	for i < n && depth > 0 {
		b := stream[i]
		if b == '\\' {
			i++
			if i >= n {
				break
			}
			esc := stream[i]
			switch esc {
			case 'n':
				buf = append(buf, '\n')
				i++
			case 'r':
				buf = append(buf, '\r')
				i++
			case 't':
				buf = append(buf, '\t')
				i++
			case 'b':
				buf = append(buf, '\b')
				i++
			case 'f':
				buf = append(buf, '\f')
				i++
			case '(', ')', '\\':
				buf = append(buf, esc)
				i++
			case '\r':
				i++
				if i < n && stream[i] == '\n' {
					i++
				}
			case '\n':
				i++
			default:
				if esc >= '0' && esc <= '7' {
					val := int(esc - '0')
					i++
					for digits := 1; digits < 3 && i < n && stream[i] >= '0' && stream[i] <= '7'; digits++ {
						val = val*8 + int(stream[i]-'0')
						i++
					}
					buf = append(buf, byte(val&0xff))
				} else {
					buf = append(buf, esc)
					i++
				}
			}
			continue
		}
		if b == '(' {
			depth++
			buf = append(buf, b)
			i++
			continue
		}
		if b == ')' {
			depth--
			i++
			if depth == 0 {
				break
			}
			buf = append(buf, b)
			continue
		}
		buf = append(buf, b)
		i++
	}

	return decodePDFBytes(buf), i
}

func parsePDFHexString(stream []byte, start int) (string, int) {
	i := start + 1 // skip '<'
	n := len(stream)
	var hexDigits []byte
	for i < n {
		b := stream[i]
		i++
		if b == '>' {
			break
		}
		if isPDFWhitespace(b) {
			continue
		}
		hexDigits = append(hexDigits, b)
	}
	if len(hexDigits)%2 == 1 {
		hexDigits = append(hexDigits, '0')
	}
	raw := make([]byte, hex.DecodedLen(len(hexDigits)))
	decodedN, err := hex.Decode(raw, hexDigits)
	if err != nil {
		return "", i
	}
	return decodePDFBytes(raw[:decodedN]), i
}

func parsePDFArray(stream []byte, start int) ([]pdfOperand, int) {
	i := start + 1 // skip '['
	n := len(stream)
	var items []pdfOperand
	for i < n {
		b := stream[i]
		if isPDFWhitespace(b) {
			i++
			continue
		}
		if b == ']' {
			i++
			break
		}
		if b == '(' {
			s, next := parsePDFLiteralString(stream, i)
			items = append(items, pdfOperand{kind: opString, str: s})
			i = next
			continue
		}
		if b == '<' {
			s, next := parsePDFHexString(stream, i)
			items = append(items, pdfOperand{kind: opString, str: s})
			i = next
			continue
		}
		tokStart := i
		for i < n && !isPDFDelimiter(stream[i]) && !isPDFWhitespace(stream[i]) {
			i++
		}
		if i > tokStart {
			if num, err := strconv.ParseFloat(string(stream[tokStart:i]), 64); err == nil {
				items = append(items, pdfOperand{kind: opNumber, num: num})
			}
		} else {
			i++
		}
	}
	return items, i
}

func decodePDFBytes(b []byte) string {
	if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
		u16 := make([]uint16, 0, (len(b)-2)/2)
		for i := 2; i+1 < len(b); i += 2 {
			u16 = append(u16, binary.BigEndian.Uint16(b[i:i+2]))
		}
		return string(utf16.Decode(u16))
	}
	// Filter non-printable control bytes while preserving whitespace.
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		if c == '\n' || c == '\r' || c == '\t' || (c >= 0x20 && c != 0x7f) {
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

func cleanExtractedPDFText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	var kept []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		// Require at least one printable non-space rune.
		hasPrintable := false
		for _, r := range trimmed {
			if !unicode.IsSpace(r) && unicode.IsPrint(r) {
				hasPrintable = true
				break
			}
		}
		if hasPrintable {
			kept = append(kept, trimmed)
		}
	}
	return strings.Join(kept, "\n")
}
