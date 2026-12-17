package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Everything below is built from report.md, which has already passed the leak
// check, so no export can contain anything the report does not.

const zipSuffix = "-codebase-report.zip"

// zipFileName names the zip after the folder the seller picked, for example
// "payments-api-codebase-report.zip", so the files in Careerflow's inbox are told apart.
func zipFileName(root string) string {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	var b strings.Builder
	for _, c := range filepath.Base(root) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteRune(c)
		case c == ' ':
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), ".-_")
	if len(name) > 60 {
		name = name[:60]
	}
	if name == "" {
		name = "codebase"
	}
	return name + zipSuffix
}

// writeExports makes report.pdf, report.xlsx and the zip (named zipFile) of all the files.
func writeExports(dir, zipFile string) error {
	md, err := readFileRetry(filepath.Join(dir, "report.md"))
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, "report.pdf"), markdownToPDF(string(md))); err != nil {
		return err
	}
	x, err := markdownToXLSX(string(md))
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, "report.xlsx"), x); err != nil {
		return err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"report.pdf", "report.md", "report.xlsx", "report.json", "inventory-row.csv", "git-history.csv", "file-sample.csv"} {
		data, err := readFileRetry(filepath.Join(dir, name))
		if err != nil {
			if name == "git-history.csv" || name == "file-sample.csv" {
				continue // only written when the folder has git history
			}
			return err
		}
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		w.Write(data)
	}
	if err := addSampleToZip(zw, dir); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, zipFile), buf.Bytes())
}

type sheet struct {
	name  string
	rows  [][]string
	head  bool
	title bool // Overview sheet: first rows are headings
}

var invalidSheet = regexp.MustCompile(`[\[\]:*?/\\]`)
var plainNum = regexp.MustCompile(`^-?\d{1,3}(,\d{3})*(\.\d+)?$|^-?\d+(\.\d+)?$`)

func sheetsFromMarkdown(md string) []sheet {
	over := sheet{name: "Overview"}
	var out []sheet
	heading := "Table"
	used := map[string]int{"Overview": 1}
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], " ")
		switch {
		case strings.TrimSpace(l) == "":
		case strings.HasPrefix(l, "```"):
			for i++; i < len(lines) && !strings.HasPrefix(lines[i], "```"); i++ { // charts live in the PDF and the page
			}
		case strings.HasPrefix(l, "# "):
			over.rows = append(over.rows, []string{inline(l[2:])})
		case strings.HasPrefix(l, "## "):
			heading = numHead.ReplaceAllString(strings.TrimSpace(l[3:]), "$2")
			over.rows = append(over.rows, nil, []string{heading})
		case strings.HasPrefix(l, "|"):
			var rows [][]string
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|"); i++ {
				cells := splitRow(lines[i])
				if strings.Trim(strings.Join(cells, ""), "-: ") == "" {
					continue
				}
				for k := range cells {
					cells[k] = inline(cells[k])
				}
				rows = append(rows, cells)
			}
			i--
			if len(rows) == 0 {
				break
			}
			name := invalidSheet.ReplaceAllString(heading, "")
			if len(name) > 28 {
				name = strings.TrimSpace(name[:28])
			}
			used[name]++
			if used[name] > 1 {
				name = fmt.Sprintf("%s %d", name, used[name])
			}
			head := false
			for _, c := range rows[0] {
				if strings.TrimSpace(c) != "" {
					head = true
				}
			}
			out = append(out, sheet{name: name, rows: rows, head: head})
		default:
			over.rows = append(over.rows, []string{inline(strings.TrimPrefix(l, "- "))})
		}
	}
	return append([]sheet{over}, out...)
}

func colName(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}

func xmlText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\t' || r == '\n' || r >= 32 && r != 0xFFFE && r != 0xFFFF && !(r >= 0xD800 && r <= 0xDFFF) {
			b.WriteRune(r)
		}
	}
	var o bytes.Buffer
	xml.EscapeText(&o, []byte(b.String()))
	return o.String()
}

func (s sheet) xml() string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	if s.head {
		b.WriteString(`<sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews>`)
	}
	ncol := 1
	for _, r := range s.rows {
		if len(r) > ncol {
			ncol = len(r)
		}
	}
	widths := make([]int, ncol)
	for _, r := range s.rows {
		for i, c := range r {
			if len(c) > widths[i] {
				widths[i] = len(c)
			}
		}
	}
	b.WriteString("<cols>")
	for i, w := range widths {
		if s.name == "Overview" {
			w = 110
		}
		w = max(10, min(w+3, 70))
		fmt.Fprintf(&b, `<col min="%d" max="%d" width="%d" customWidth="1"/>`, i+1, i+1, w)
	}
	b.WriteString("</cols><sheetData>")
	for ri, r := range s.rows {
		fmt.Fprintf(&b, `<row r="%d">`, ri+1)
		for ci, c := range r {
			ref := colName(ci) + strconv.Itoa(ri+1)
			style := 3
			switch {
			case s.name == "Overview" && len(r) == 1 && (ri == 0 || (ri > 0 && s.rows[ri-1] == nil)):
				style = 2
			case s.head && ri == 0:
				style = 1
			}
			if plainNum.MatchString(c) && style == 3 {
				fmt.Fprintf(&b, `<c r="%s" s="4"><v>%s</v></c>`, ref, strings.ReplaceAll(c, ",", ""))
			} else {
				fmt.Fprintf(&b, `<c r="%s" s="%d" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, style, xmlText(c))
			}
		}
		b.WriteString("</row>")
	}
	b.WriteString("</sheetData></worksheet>")
	return b.String()
}

const xlsxStyles = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
	`<fonts count="3"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><color rgb="FFFFFFFF"/><name val="Calibri"/></font><font><b/><sz val="12"/><color rgb="FF101828"/><name val="Calibri"/></font></fonts>` +
	`<fills count="3"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill><fill><patternFill patternType="solid"><fgColor rgb="FF1570EF"/><bgColor indexed="64"/></patternFill></fill></fills>` +
	`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
	`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
	`<cellXfs count="5"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
	`<xf numFmtId="0" fontId="1" fillId="2" borderId="0" xfId="0" applyFont="1" applyFill="1"/>` +
	`<xf numFmtId="0" fontId="2" fillId="0" borderId="0" xfId="0" applyFont="1"/>` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0" applyAlignment="1"><alignment vertical="top" wrapText="1"/></xf>` +
	`<xf numFmtId="3" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1" applyAlignment="1"><alignment vertical="top"/></xf></cellXfs>` +
	`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`

func markdownToXLSX(md string) ([]byte, error) {
	sheets := sheetsFromMarkdown(md)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write([]byte(body))
		return err
	}
	ct := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>`
	wb := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>`
	rels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
	for i, s := range sheets {
		n := i + 1
		ct += fmt.Sprintf(`<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, n)
		wb += fmt.Sprintf(`<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, xmlText(s.name), n, n)
		rels += fmt.Sprintf(`<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, n, n)
		if err := add(fmt.Sprintf("xl/worksheets/sheet%d.xml", n), s.xml()); err != nil {
			return nil, err
		}
	}
	rels += fmt.Sprintf(`<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`, len(sheets)+1)
	for name, body := range map[string]string{
		"[Content_Types].xml":        ct + `</Types>`,
		"_rels/.rels":                `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
		"xl/workbook.xml":            wb + `</sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": rels,
		"xl/styles.xml":              xlsxStyles,
	} {
		if err := add(name, body); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
