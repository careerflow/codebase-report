package main

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// A small PDF writer for report.md, using only the standard library. It lays
// out headings, paragraphs, bullets and tables with the built-in Helvetica
// fonts. It only ever sees text that has already passed the leak check.

const (
	pgW, pgH = 595.28, 841.89
	margin   = 50.0
	avail    = pgW - 2*margin
)

type rgb [3]float64

var (
	cBlue  = rgb{0.082, 0.439, 0.937} // #1570EF
	cDeep  = rgb{0.09, 0.36, 0.827}   // #175CD3
	cInk   = rgb{0.063, 0.094, 0.157} // #101828
	cBody  = rgb{0.31, 0.36, 0.396}   // #4F5C65
	cMute  = rgb{0.4, 0.44, 0.52}     // #667085
	cLine  = rgb{0.918, 0.925, 0.941} // #EAECF0
	cTint  = rgb{0.937, 0.973, 1.0}   // #EFF8FF
	cZebra = rgb{0.976, 0.98, 0.984}  // #F9FAFB
	cWhite = rgb{1, 1, 1}
)

// Helvetica and Helvetica-Bold widths for ASCII 32..126, per 1000 units.
var helv = [95]int{278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584}

var helvB = [95]int{278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
	975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
	333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
	611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584}

var winAnsi = map[rune]byte{'•': 0x95, '–': 0x96, '—': 0x97, '’': 0x92, '‘': 0x91, '“': 0x93, '”': 0x94, '…': 0x85, '€': 0x80}

// clean keeps what the built-in fonts can show (ASCII, Latin-1 and common
// punctuation); anything else becomes "?".
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 32 && r <= 126, r >= 160 && r <= 255:
			b.WriteRune(r)
		case winAnsi[r] != 0:
			b.WriteRune(r)
		case r == '\t':
			b.WriteByte(' ')
		case r == '\n' || r == '\r':
			b.WriteByte(' ')
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}

func width(s string, size float64, bold bool) float64 {
	t := &helv
	if bold {
		t = &helvB
	}
	w := 0
	for _, r := range s {
		if r >= 32 && r <= 126 {
			w += t[r-32]
		} else {
			w += 556
		}
	}
	return float64(w) * size / 1000
}

func esc(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '(' || r == ')' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 128:
			b.WriteRune(r)
		case winAnsi[r] != 0:
			fmt.Fprintf(&b, "\\%03o", winAnsi[r])
		default:
			fmt.Fprintf(&b, "\\%03o", r)
		}
	}
	return b.String()
}

type pdf struct {
	pages  [][]byte
	cur    bytes.Buffer
	y      float64
	n      int
	footer string
}

func (p *pdf) col(c rgb, stroke bool) {
	op := "rg"
	if stroke {
		op = "RG"
	}
	fmt.Fprintf(&p.cur, "%.3f %.3f %.3f %s\n", c[0], c[1], c[2], op)
}

func (p *pdf) rect(x, y, w, h float64, c rgb) {
	p.col(c, false)
	fmt.Fprintf(&p.cur, "%.2f %.2f %.2f %.2f re f\n", x, y, w, h)
}

func (p *pdf) hline(x1, x2, y float64, c rgb, lw float64) {
	p.col(c, true)
	fmt.Fprintf(&p.cur, "%.2f w %.2f %.2f m %.2f %.2f l S\n", lw, x1, y, x2, y)
}

func (p *pdf) text(x, y float64, s string, size float64, bold bool, c rgb) {
	if s == "" {
		return
	}
	p.col(c, false)
	f := "F1"
	if bold {
		f = "F2"
	}
	fmt.Fprintf(&p.cur, "BT /%s %.1f Tf %.2f %.2f Td (%s) Tj ET\n", f, size, x, y, esc(clean(s)))
}

func (p *pdf) circle(cx, cy, r float64, c rgb) {
	k := 0.5523 * r
	p.col(c, false)
	fmt.Fprintf(&p.cur, "%.2f %.2f m %.2f %.2f %.2f %.2f %.2f %.2f c %.2f %.2f %.2f %.2f %.2f %.2f c %.2f %.2f %.2f %.2f %.2f %.2f c %.2f %.2f %.2f %.2f %.2f %.2f c f\n",
		cx+r, cy, cx+r, cy+k, cx+k, cy+r, cx, cy+r, cx-k, cy+r, cx-r, cy+k, cx-r, cy, cx-r, cy-k, cx-k, cy-r, cx, cy-r, cx+k, cy-r, cx+r, cy-k, cx+r, cy)
}

func (p *pdf) newPage() {
	if p.n > 0 {
		p.pages = append(p.pages, append([]byte(nil), p.cur.Bytes()...))
	}
	p.n++
	p.cur.Reset()
	if p.n == 1 {
		p.rect(0, pgH-84, pgW, 84, cBlue)
		p.circle(margin+14, pgH-42, 14, cWhite)
		p.text(margin+8.6, pgH-47, "C", 15, true, cBlue)
		p.text(margin+38, pgH-47.5, "Careerflow.ai", 18, true, cWhite)
		lbl := "CODEBASE REPORT"
		p.text(pgW-margin-width(lbl, 9.5, true)-1.5*float64(len(lbl)), pgH-45, lbl, 9.5, true, cWhite)
		p.y = pgH - 84 - 34
	} else {
		p.rect(0, pgH-5, pgW, 5, cBlue)
		p.y = pgH - margin
	}
}

func (p *pdf) need(h float64) {
	if p.y-h < 62 {
		p.newPage()
	}
}

func wrap(s string, w, size float64, bold bool) []string {
	var lines []string
	cur := ""
	flush := func() {
		if cur != "" {
			lines = append(lines, cur)
		}
		cur = ""
	}
	for _, word := range strings.Fields(clean(s)) {
		for width(word, size, bold) > w { // break very long words (paths, hosts)
			cut := 1
			for cut < len(word) && width(word[:cut+1], size, bold) <= w {
				cut++
			}
			flush()
			lines = append(lines, word[:cut])
			word = word[cut:]
		}
		try := word
		if cur != "" {
			try = cur + " " + word
		}
		if width(try, size, bold) <= w {
			cur = try
		} else {
			flush()
			cur = word
		}
	}
	flush()
	if len(lines) == 0 {
		lines = []string{""}
	}
	return lines
}

func (p *pdf) para(s string, indent, size float64, c rgb, bold bool) {
	lead := size * 1.45
	for _, l := range wrap(s, avail-indent, size, bold) {
		p.need(lead)
		p.y -= lead
		p.text(margin+indent, p.y+size*0.25, l, size, bold, c)
	}
}

func inline(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.ReplaceAll(s, "\\|", "|")
}

func splitRow(l string) []string {
	l = strings.ReplaceAll(strings.TrimSpace(l), "\\|", "\x00")
	l = strings.TrimSuffix(strings.TrimPrefix(l, "|"), "|")
	cells := strings.Split(l, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(strings.ReplaceAll(cells[i], "\x00", "|"))
	}
	return cells
}

var numHead = regexp.MustCompile(`^(\d+)\.\s+(.*)$`)

func (p *pdf) heading(s string) {
	p.need(120) // keep the heading together with what follows
	p.y -= 20
	if m := numHead.FindStringSubmatch(s); m != nil {
		p.rect(margin, p.y-5, 20, 20, cBlue)
		p.text(margin+10-width(m[1], 10, true)/2, p.y+1, m[1], 10, true, cWhite)
		p.text(margin+30, p.y, m[2], 14.5, true, cInk)
	} else {
		p.rect(margin, p.y-4, 3.5, 19, cBlue)
		p.text(margin+12, p.y, s, 14.5, true, cInk)
	}
	p.y -= 14
}

// cards shows the "Key facts" table as tiles.
func (p *pdf) cards(rows [][]string) {
	var small, wide [][]string
	for _, r := range rows {
		if len(r) < 2 {
			continue
		}
		if len(clean(inline(r[1]))) <= 10 {
			small = append(small, r)
		} else {
			wide = append(wide, r)
		}
	}
	const gap, h = 10.0, 58.0
	n := len(small)
	if n > 4 {
		n = 4
	}
	for s := 0; s < len(small); s += n {
		cw := (avail - gap*float64(n-1)) / float64(n)
		p.need(h + 12)
		top := p.y
		for i, r := range small[s:min(s+n, len(small))] {
			x := margin + float64(i)*(cw+gap)
			p.rect(x, top-h, cw, h, cTint)
			p.rect(x, top-h, 3.5, h, cBlue)
			p.text(x+16, top-27, inline(r[1]), 21, true, cInk)
			p.text(x+16, top-45, inline(r[0]), 9, false, cMute)
		}
		p.y = top - h - gap
	}
	for _, r := range wide {
		lines := wrap(inline(r[1]), avail-32, 11, true)
		hh := 34 + float64(len(lines))*15
		p.need(hh + 12)
		top := p.y
		p.rect(margin, top-hh, avail, hh, cTint)
		p.rect(margin, top-hh, 3.5, hh, cBlue)
		p.text(margin+16, top-18, inline(r[0]), 9, false, cMute)
		for i, l := range lines {
			p.text(margin+16, top-34-float64(i)*15, l, 11, true, cInk)
		}
		p.y = top - hh - gap
	}
}

func (p *pdf) table(rows [][]string, right []bool) {
	n := len(rows[0])
	const size, pad = 9.0, 7.0
	hasHead := false
	for _, c := range rows[0] {
		if strings.TrimSpace(c) != "" {
			hasHead = true
		}
	}
	nat := make([]float64, n)
	for ri, r := range rows {
		for i := 0; i < n && i < len(r); i++ {
			if w := width(clean(inline(r[i])), size, ri == 0 && hasHead) + 2*pad; w > nat[i] {
				nat[i] = w
			}
		}
	}
	fair, fixed, wideSum, sum := avail/float64(n), 0.0, 0.0, 0.0
	for _, w := range nat {
		sum += w
		if w <= fair {
			fixed += w
		} else {
			wideSum += w
		}
	}
	cw := make([]float64, n)
	for i, w := range nat {
		switch {
		case sum <= avail:
			cw[i] = w * avail / sum
		case w <= fair:
			cw[i] = w
		default:
			cw[i] = w * (avail - fixed) / wideSum
		}
	}
	row := func(r []string, head bool, zebra bool) {
		lines := make([][]string, n)
		maxL := 1
		for i := 0; i < n; i++ {
			cell := ""
			if i < len(r) {
				cell = inline(r[i])
			}
			lines[i] = wrap(cell, cw[i]-2*pad, size, head)
			if len(lines[i]) > maxL {
				maxL = len(lines[i])
			}
		}
		h := float64(maxL)*12.5 + 10
		top := p.y
		switch {
		case head:
			p.rect(margin, top-h, avail, h, cBlue)
		case zebra:
			p.rect(margin, top-h, avail, h, cZebra)
		}
		x := margin
		for i := 0; i < n; i++ {
			for j, l := range lines[i] {
				tx := x + pad
				if right[i] {
					tx = x + cw[i] - pad - width(l, size, head)
				}
				col := cBody
				if head {
					col = cWhite
				} else if i == 0 {
					col = cInk
				}
				p.text(tx, top-5-size-float64(j)*12.5+1.5, l, size, head, col)
			}
			x += cw[i]
		}
		p.y = top - h
	}
	body := rows
	if hasHead {
		body = rows[1:]
		p.need(60)
		row(rows[0], true, false)
	}
	for i, r := range body {
		hNeeded := 24.0
		if p.y-hNeeded < 62 {
			p.newPage()
			if hasHead {
				row(rows[0], true, false)
			}
		}
		row(r, false, i%2 == 1)
	}
	p.hline(margin, margin+avail, p.y, cLine, 0.8)
	p.y -= 14
}

// markdownToPDF converts the report's Markdown to PDF bytes.
func markdownToPDF(md string) []byte {
	p := &pdf{footer: "Careerflow.ai   |   Codebase report   |   Review before sharing"}
	p.newPage()
	lastH2 := ""
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], " ")
		switch {
		case strings.TrimSpace(l) == "":
		case strings.HasPrefix(l, "```chart"):
			kind := strings.TrimSpace(strings.TrimPrefix(l, "```chart"))
			var block []string
			for i++; i < len(lines) && !strings.HasPrefix(lines[i], "```"); i++ {
				block = append(block, lines[i])
			}
			p.chart(kind, block)
		case strings.HasPrefix(l, "# "):
			p.need(80)
			p.para(l[2:], 0, 24, cInk, true)
			p.y -= 2
		case strings.HasPrefix(l, "## "):
			lastH2 = strings.TrimSpace(l[3:])
			p.heading(lastH2)
		case strings.HasPrefix(l, "|"):
			var rows [][]string
			var right []bool
			for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|"); i++ {
				cells := splitRow(lines[i])
				if strings.Trim(strings.Join(cells, ""), "-: ") == "" {
					right = make([]bool, len(cells))
					for k, c := range cells {
						right[k] = strings.HasSuffix(c, ":")
					}
					continue
				}
				rows = append(rows, cells)
			}
			i--
			if len(rows) == 0 {
				break
			}
			if len(right) != len(rows[0]) {
				right = make([]bool, len(rows[0]))
			}
			if lastH2 == "Key facts" {
				p.cards(rows)
			} else {
				p.table(rows, right)
			}
		case strings.HasPrefix(l, "- "):
			item := inline(l[2:])
			label, rest, found := strings.Cut(item, ": ")
			p.need(20)
			p.circle(margin+4, p.y-10.5, 2.2, cBlue)
			if found && len(label) < 40 {
				p.y -= 15
				p.text(margin+16, p.y+2.6, label, 10, true, cInk)
				p.para(rest, 16, 10, cBody, false)
			} else {
				p.para(item, 16, 10, cBody, false)
			}
			p.y -= 4
		case strings.HasPrefix(l, "**") && strings.Contains(l[2:], "**"):
			end := strings.Index(l[2:], "**") + 2
			p.y -= 6
			p.para(l[2:end], 0, 10.5, cInk, true)
			if rest := strings.TrimSpace(strings.TrimLeft(inline(l[end+2:]), " :")); rest != "" {
				p.para(rest, 0, 10, cBody, false)
			}
			p.y -= 3
		default:
			p.para(inline(l), 0, 10.5, cBody, false)
			p.y -= 5
		}
	}
	p.pages = append(p.pages, append([]byte(nil), p.cur.Bytes()...))
	return p.assemble()
}

func (p *pdf) assemble() []byte {
	// Footers, now that the page count is known.
	for i := range p.pages {
		p.cur.Reset()
		p.hline(margin, pgW-margin, 42, cLine, 0.6)
		p.text(margin, 28, p.footer, 8.5, false, cMute)
		pn := fmt.Sprintf("Page %d of %d", i+1, len(p.pages))
		p.text(pgW-margin-width(pn, 8.5, false), 28, pn, 8.5, false, cMute)
		p.pages[i] = append(p.pages[i], p.cur.Bytes()...)
	}
	var out bytes.Buffer
	var offs []int
	obj := func(body string) {
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offs), body)
	}
	out.WriteString("%PDF-1.4\n")
	nObj := 4 + 2*len(p.pages)
	var kids []string
	for i := range p.pages {
		kids = append(kids, fmt.Sprintf("%d 0 R", 6+2*i))
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(p.pages), strings.Join(kids, " ")))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	for i, c := range p.pages {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		w.Write(c)
		w.Close()
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", len(offs), z.Len())
		out.Write(z.Bytes())
		out.WriteString("\nendstream\nendobj\n")
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>", pgW, pgH, 5+2*i))
	}
	x := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", nObj+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", nObj+1, x)
	return out.Bytes()
}

type chartItem struct {
	label string
	val   float64
}

// readChart takes the lines of a "```chart" block: first the title, then "label | value".
func readChart(lines []string) (string, []chartItem) {
	title := ""
	var items []chartItem
	for i, l := range lines {
		if i == 0 {
			title = strings.TrimSpace(l)
			continue
		}
		lab, v, ok := strings.Cut(l, " | ")
		if !ok {
			continue
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err == nil {
			items = append(items, chartItem{strings.TrimSpace(lab), f})
		}
	}
	return title, items
}

func fit(s string, w, size float64) string {
	if width(s, size, false) <= w {
		return s
	}
	if strings.Contains(s, "/") { // paths: keep the end, which names the file
		for len(s) > 1 && width("..."+s, size, false) > w {
			s = s[1:]
		}
		return "..." + s
	}
	for len(s) > 1 && width(s+"...", size, false) > w {
		s = s[:len(s)-1]
	}
	return s + "..."
}

func maxVal(items []chartItem) float64 {
	m := 0.0
	for _, it := range items {
		if it.val > m {
			m = it.val
		}
	}
	if m == 0 {
		m = 1
	}
	return m
}

// chart draws a horizontal "bars" chart or a vertical "columns" chart.
func (p *pdf) chart(kind string, lines []string) {
	title, items := readChart(lines)
	if len(items) == 0 {
		return
	}
	mx := maxVal(items)
	if kind == "columns" {
		const plotH, labH = 78.0, 26.0
		p.need(plotH + labH + 40)
		p.y -= 10
		p.text(margin, p.y, title, 10.5, true, cInk)
		top := p.y - 12
		base := top - plotH
		p.hline(margin, margin+avail, base, cLine, 0.8)
		slot := avail / float64(len(items))
		bw := slot * 0.62
		step := 1
		for float64(step)*slot < 34 {
			step++
		}
		for i, it := range items {
			x := margin + float64(i)*slot + (slot-bw)/2
			h := it.val / mx * (plotH - 12)
			if h < 0.6 && it.val > 0 {
				h = 0.6
			}
			p.rect(x, base, bw, h, cBlue)
			if i%step == 0 || i == len(items)-1 {
				lab := fit(it.label, slot*float64(step)-2, 7)
				p.text(x+bw/2-width(lab, 7, false)/2, base-10, lab, 7, false, cMute)
			}
			if it.val > 0 && (len(items) <= 14 || it.val == mx) {
				v := num(int(it.val))
				p.text(x+bw/2-width(v, 7, true)/2, base+h+3, v, 7, true, cInk)
			}
		}
		p.y = base - labH
		return
	}
	const rowH, labW, valW = 16.0, 170.0, 58.0
	p.need(rowH*float64(len(items)) + 36)
	p.y -= 10
	p.text(margin, p.y, title, 10.5, true, cInk)
	p.y -= 8
	barW := avail - labW - valW
	for _, it := range items {
		p.y -= rowH
		p.text(margin, p.y+3, fit(it.label, labW-8, 8.5), 8.5, false, cBody)
		p.rect(margin+labW, p.y, barW, 10, cTint)
		w := it.val / mx * barW
		if w < 1 && it.val > 0 {
			w = 1
		}
		p.rect(margin+labW, p.y, w, 10, cBlue)
		p.text(margin+labW+barW+6, p.y+2, num(int(it.val)), 8.5, true, cInk)
	}
	p.y -= 8
}
