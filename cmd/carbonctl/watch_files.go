package main

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"git.kuhree.com/kuhree.com/carbonctl/api"
	"git.kuhree.com/kuhree.com/carbonctl/printer"
)

type page int

const (
	jobsPage page = iota
	filesPage
	fileModel
	fileLayer
	jobModel
	filterPage
)
const (
	upKey byte = 128 + iota
	downKey
	rightKey
	leftKey
)

type browser struct {
	page     page
	files    []api.File
	allFiles []api.File
	query    string
	cursor   int
	notice   string
	rotation angle
	estimate string
}

func (b browser) opened() api.File {
	if b.page == fileLayer || b.page == fileModel {
		return b.files[b.cursor]
	}
	return api.File{}
}

func (b *browser) listed(files []api.File) {
	b.files = slices.DeleteFunc(files, func(f api.File) bool { return f.IsFolder })
	slices.SortStableFunc(b.files, func(a, c api.File) int {
		return cmp.Or(c.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.Name, c.Name))
	})
	b.allFiles = b.files
	b.filter()
	b.notice = "No files on the printer."
	if files == nil {
		b.notice = "Could not list files · r retry"
	}
}

const (
	maximumQueryBytes = 128
	// Narrower than this, a file is its name alone.
	fileColumnsMinimum = 56
)

func (b *browser) filter() {
	b.cursor = 0
	b.files = b.allFiles
	if b.query == "" {
		return
	}
	b.files = nil
	needle := strings.ToLower(b.query)
	for _, file := range b.allFiles {
		if strings.Contains(strings.ToLower(file.Name), needle) {
			b.files = append(b.files, file)
		}
	}
}

func (p *preview) browse(key byte) {
	switch key {
	case upKey:
		p.cursor = max(0, p.cursor-1)
	case downKey:
		p.cursor = max(0, min(len(p.files)-1, p.cursor+1))
	case '\r', '\n':
		if len(p.files) > 0 {
			p.page = fileModel
			p.rotation = initialAngle
			p.Layer = 0
		}
	case 27:
		p.page = filesPage
		p.query = ""
		p.filter()
	case 8, 127:
		if len(p.query) > 0 {
			p.query = p.query[:len(p.query)-1]
			p.filter()
		}
	default:
		if key >= ' ' && key <= '~' && len(p.query) < maximumQueryBytes {
			p.query += string(key)
			p.filter()
		}
	}
}

func (p *preview) goBack() {
	switch p.page {
	case fileLayer, fileModel:
		p.page = filesPage
		if p.query != "" {
			p.page = filterPage
		}
	default:
		p.page = jobsPage
	}
	p.Layer = 0
}

// navigate reports whether to request a fresh directory listing.
func (p *preview) navigate(key byte) bool {
	if p.page == filterPage {
		p.browse(key)
		return false
	}
	switch key {
	case 'f':
		p.selection = selection{}
		p.page = jobsPage
	case 'b':
		return p.openFiles()
	case 8, 127, 27:
		p.goBack()
	default:
		return p.navigatePage(key)
	}
	return false
}

func (p *preview) openFiles() bool {
	p.page = filesPage
	p.notice = "Loading files…"
	p.files = nil
	p.allFiles = nil
	p.query = ""
	p.cursor = 0
	return true
}

func (p *preview) navigatePage(key byte) bool {
	switch p.page {
	case filesPage:
		switch key {
		case '/':
			p.page = filterPage
		case 'r':
			return p.openFiles()
		case 'g':
			p.cursor = 0
		case 'G':
			p.cursor = max(0, len(p.files)-1)
		case 'k':
			p.browse(upKey)
		case 'j':
			p.browse(downKey)
		case upKey, downKey, '\r', '\n':
			p.browse(key)
		}
	case jobModel, fileModel:
		p.turn(key)
	case jobsPage, fileLayer:
		if key == 'm' && p.job().Exists() {
			if p.page == fileLayer {
				p.page = fileModel
			} else {
				p.page = jobModel
			}
			p.rotation = initialAngle
		} else if p.page == jobsPage || key == 'h' || key == 'l' {
			p.selection = p.press(key, len(p.Jobs), p.layer(), len(p.Layers.Paths))
		}
	}
	return false
}

func (p *preview) turn(key byte) {
	switch key {
	case leftKey:
		p.rotation.yaw -= turnRadians
	case rightKey:
		p.rotation.yaw += turnRadians
	case upKey:
		p.rotation.pitch += turnRadians
	case downKey:
		p.rotation.pitch -= turnRadians
	case '0':
		p.rotation = initialAngle
	case 'm', 'h', 'l':
		if p.page == fileModel {
			p.page = fileLayer
		} else {
			p.page = jobsPage
		}
		p.selection = p.press(key, len(p.Jobs), p.layer(), len(p.Layers.Paths))
	}
}

func (b browser) directory(width, height int) []watchLine {
	if len(b.files) == 0 && b.page != filterPage {
		return []watchLine{
			{Text: pair("Printer files", "0 files", width), Style: styleBold},
			{Text: rule(width), Style: styleRule},
			{Text: b.notice, Style: styleDim},
		}
	}
	headerRight := "Newest first"
	headerLeft := fmt.Sprintf("Printer files · %d of %d", b.cursor+1, len(b.files))
	headerStyle := styleBold
	if b.page == filterPage {
		prompt := b.query
		if len(prompt) > width/2 {
			prompt = "…" + prompt[len(prompt)-width/2:]
		}
		headerLeft = "Filter /" + prompt + "_"
		headerRight = fmt.Sprintf("%d of %d files", len(b.files), len(b.allFiles))
		headerStyle = styleActive
	}
	columns := "Size   Layers   Date      "
	if width < fileColumnsMinimum {
		columns = ""
	}
	lines := []watchLine{{Text: pair(headerLeft, headerRight, width), Style: headerStyle}}
	if height >= usableRows {
		lines = append(lines, watchLine{Text: pair("  Name", columns, width), Style: styleDim}, watchLine{Text: rule(width), Style: styleRule})
	}
	if b.page == filterPage && len(b.files) == 0 {
		message := "No matches"
		if len(b.allFiles) == 0 {
			message = b.notice
		}
		return append(lines, watchLine{Text: message, Style: styleDim})
	}
	rows := max(1, height-len(lines)-1)
	first := max(0, min(b.cursor-rows/2, len(b.files)-rows))
	for i := first; i < min(first+rows, len(b.files)); i++ {
		lines = append(lines, b.fileLine(i, width))
	}
	return lines
}

func (b browser) fileLine(index, width int) watchLine {
	f := b.files[index]
	marker, style := "  ", stylePlain
	if index == b.cursor {
		marker, style = "> ", styleActive
	}
	size := fmt.Sprintf("%.1f MB", float64(f.Bytes)/1e6)
	if f.Bytes < 1e6 {
		size = fmt.Sprintf("%.1f kB", float64(f.Bytes)/1e3)
	}
	right := fmt.Sprintf("%9s %8d   %s", size, f.TotalLayers, f.CreatedAt.Format("2006-01-02"))
	if width < fileColumnsMinimum {
		right = ""
	}
	name := safeText(f.Name)
	space := width - len([]rune(right)) - 4
	if space >= 10 && len([]rune(name)) > space {
		runes := []rune(name)
		name = string(runes[:space/2]) + "…" + string(runes[len(runes)-(space-1)/2:])
	}
	return watchLine{Text: pair(marker+name, right, width), Style: style}
}

func slicerEstimate(data []byte) string {
	const maximumFieldBytes = 64
	field := func(label string) string {
		_, tail, ok := bytes.Cut(data, []byte(label))
		if !ok {
			return "—"
		}
		line, _, _ := bytes.Cut(tail[:min(len(tail), maximumFieldBytes)], []byte("\n"))
		return safeText(strings.TrimSpace(string(line)))
	}
	grams := field("; total filament used [g] = ")
	if grams != "—" {
		grams += " g"
	}
	return "Est. " + field("; estimated printing time (normal mode) = ") + " · Filament " + grams
}

func (b browser) fileJob() printer.Job {
	f := b.opened()
	return printer.Job{TaskID: fmt.Sprintf("file:%s:%d:%s", f.CreatedAt.Format(time.RFC3339Nano), f.Bytes, f.Path), Filename: f.Name}
}
