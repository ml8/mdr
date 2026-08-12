package main

import (
	"bytes"
	"flag"
	"fmt"
	htmlesc "html"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	mathjax "github.com/litao91/goldmark-mathjax"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
)

var (
	port     = flag.Int("port", 8080, "port")
	pdf      = flag.Bool("pdf", false, "generate PDF")
	oneshot  = flag.Bool("oneshot", false, "render once and exit")
	filePath string
	fileName string
	rootDir  string
	dirMode  bool
	md       goldmark.Markdown
	tmpl     *template.Template
)

const htmlTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>{{.Title}}</title>
    <link rel="stylesheet" href="https://cdnjs.cloudflare.com/ajax/libs/github-markdown-css/5.5.1/github-markdown.min.css">
    <script>
        MathJax = {
            tex: {
                inlineMath: [['$', '$'], ['\\(', '\\)']]
            }
        };
    </script>
    <script id="MathJax-script" async src="https://cdn.jsdelivr.net/npm/mathjax@3/es5/tex-chtml.js"></script>
    <style>
        .markdown-body {
            box-sizing: border-box;
            min-width: 200px;
            max-width: 980px;
            margin: 0 auto;
            padding: 45px;
        }

        @media (max-width: 767px) {
            .markdown-body {
                padding: 15px;
            }
        }

        .tree-toggle {
            position: fixed;
            top: 10px;
            right: 10px;
            z-index: 1000;
            padding: 4px 8px;
            border-radius: 6px;
            border: 1px solid #d0d7de;
            background: #f6f8fa;
            font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
            font-size: 12px;
            line-height: 1;
            cursor: pointer;
        }

        .tree-toggle:hover {
            background: #eaeef2;
        }

        .tree-panel {
            display: none;
            position: fixed;
            top: 40px;
            right: 10px;
            z-index: 1000;
            width: 340px;
            max-height: 75vh;
            overflow: auto;
            background: #fff;
            border: 1px solid #d0d7de;
            border-radius: 6px;
            box-shadow: 0 4px 12px rgba(0,0,0,0.15);
            padding: 10px;
        }

        .tree-panel pre.tree-ascii {
            margin: 0;
            font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
            font-size: 12px;
            line-height: 1.4;
            white-space: pre;
        }

        .tree-panel a {
            text-decoration: none;
        }
    </style>
</head>
<body>
    {{if .DirMode}}
    <button id="tree-toggle" class="tree-toggle" title="Browse directory tree">tree</button>
    <div id="tree-panel" class="tree-panel"></div>
    <script>
        (function() {
            const btn = document.getElementById('tree-toggle');
            const panel = document.getElementById('tree-panel');
            btn.addEventListener('click', function() {
                if (panel.style.display === 'block') {
                    panel.style.display = 'none';
                    return;
                }
                panel.style.display = 'block';
                if (!panel.dataset.loaded) {
                    fetch('/tree?p=' + encodeURIComponent({{.Path}}))
                        .then(response => response.text())
                        .then(html => {
                            panel.innerHTML = html;
                            panel.dataset.loaded = '1';
                        })
                        .catch(console.error);
                }
            });
        })();
    </script>
    {{end}}
    <article class="markdown-body">
        {{.Content}}
    </article>
    {{if .Watch}}
    <script>
        const initialLastModified = {{.LastModified}};
        setInterval(() => {
            fetch('/poll?p=' + encodeURIComponent({{.Path}}))
                .then(response => response.text())
                .then(lastModified => {
                    if (parseInt(lastModified) > initialLastModified) {
                        window.location.reload();
                    }
                })
                .catch(console.error);
        }, 1000);
    </script>
    {{end}}
</body>
</html>
`

type PageData struct {
	Title        string
	Content      template.HTML
	Path         string
	LastModified int64
	Watch        bool
	DirMode      bool
}

func main() {
	flag.Parse()

	if flag.NArg() < 1 {
		fmt.Fprintf(os.Stderr, "Usage: %s [options] <markdown-file-or-directory>\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "Options:\n")
		flag.PrintDefaults()
		os.Exit(1)
	}

	arg := flag.Arg(0)
	info, err := os.Stat(arg)
	if err != nil {
		log.Fatalf("Error accessing %s: %v", arg, err)
	}
	if info.IsDir() {
		dirMode = true
		rootDir = arg
	} else {
		filePath = arg
		fileName = filepath.Base(arg)
	}

	if dirMode && (*pdf || *oneshot) {
		log.Fatal("-pdf and -oneshot are only supported for single files")
	}

	// markdown
	md = goldmark.New(
		goldmark.WithExtensions(
			extension.GFM,
			mathjax.MathJax,
		),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
		),
		goldmark.WithRendererOptions(
			html.WithHardWraps(),
			html.WithXHTML(),
		),
	)
	tmpl, err = template.New("markdown").Parse(htmlTemplate)
	if err != nil {
		log.Fatalf("Error parsing template: %v", err)
	}

	if *oneshot {
		if *pdf {
			pdfPath := filePath[0:len(filePath)-len(filepath.Ext(filePath))] + ".pdf"
			log.Println("Generating PDF with Pandoc...")
			if err := generatePDF(filePath, pdfPath); err != nil {
				log.Fatalf("Error generating PDF: %v", err)
			}
			log.Printf("PDF saved to %s", pdfPath)
			return
		}

		content, err := os.ReadFile(filePath)
		if err != nil {
			log.Fatalf("Error reading file: %v", err)
		}

		var htmlBuf bytes.Buffer
		if err := md.Convert(content, &htmlBuf); err != nil {
			log.Fatalf("Error rendering markdown: %v", err)
		}

		data := PageData{
			Title:        fileName,
			Content:      template.HTML(htmlBuf.Bytes()),
			LastModified: 0,
			Watch:        false,
		}

		if err := tmpl.Execute(os.Stdout, data); err != nil {
			log.Fatalf("Error executing template: %v", err)
		}
		return
	}

	// server
	http.HandleFunc("/", serveMarkdown)
	http.HandleFunc("/poll", pollHandler)
	http.HandleFunc("/tree", treeHandler)

	addr := fmt.Sprintf(":%d", *port)
	fmt.Printf("Serving %s at http://localhost%s\n", arg, addr)

	if *pdf {
		go startPDFWatcher()
	}

	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatalf("Error starting server: %v", err)
	}
}

func startPDFWatcher() {
	pdfPath := filePath[0:len(filePath)-len(filepath.Ext(filePath))] + ".pdf"
	var lastMod int64

	for {
		info, err := os.Stat(filePath)
		if err != nil {
			log.Printf("Error stating file: %v", err)
			time.Sleep(1 * time.Second)
			continue
		}

		if info.ModTime().UnixNano() > lastMod {
			lastMod = info.ModTime().UnixNano()
			log.Println("Generating PDF with Pandoc...")
			if err := generatePDF(filePath, pdfPath); err != nil {
				log.Printf("Error generating PDF: %v", err)
			} else {
				log.Printf("PDF saved to %s", pdfPath)
			}
		}
		time.Sleep(1 * time.Second)
	}
}

func generatePDF(inputPath, outputPath string) error {
	cmd := exec.Command("pandoc", inputPath, "-o", outputPath, "--pdf-engine=pdflatex", "-V", "geometry:margin=1in")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("pandoc failed: %s: %w", string(output), err)
	}
	return nil
}

func serveMarkdown(w http.ResponseWriter, r *http.Request) {
	fsPath := filePath
	if dirMode {
		p, ok := resolve(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		info, err := os.Stat(p)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if info.IsDir() {
			// Redirect to a trailing slash so relative links inside the
			// directory's index resolve against the directory itself.
			if !strings.HasSuffix(r.URL.Path, "/") {
				http.Redirect(w, r, r.URL.Path+"/", http.StatusFound)
				return
			}
			idx := indexFile(p)
			if idx == "" {
				renderListing(w, p, r.URL.Path)
				return
			}
			p = idx
		} else if !isMarkdown(p) {
			// Serve images, PDFs, and other assets as-is so they can be
			// linked from markdown.
			http.ServeFile(w, r, p)
			return
		}
		fsPath = p
	}
	renderFile(w, fsPath, r.URL.Path)
}

func pollHandler(w http.ResponseWriter, r *http.Request) {
	p, ok := fsPathFor(r.URL.Query().Get("p"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(p)
	if err != nil {
		http.Error(w, "Error getting file info", http.StatusInternalServerError)
		return
	}
	fmt.Fprintf(w, "%d", info.ModTime().UnixNano())
}

// treeHandler renders a nested HTML tree of the markdown files under the
// directory that contains the file identified by the "p" query parameter
// (or the directory itself, if "p" refers to a directory).
func treeHandler(w http.ResponseWriter, r *http.Request) {
	if !dirMode {
		http.NotFound(w, r)
		return
	}
	fsPath, ok := resolve(r.URL.Query().Get("p"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	dir := fsPath
	if info, err := os.Stat(fsPath); err != nil || !info.IsDir() {
		dir = filepath.Dir(fsPath)
	}

	treeHTML, err := buildTree(dir, rootDir)
	if err != nil {
		http.Error(w, "Error building tree", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, treeHTML)
}

// buildTree renders dir's subdirectories and .md files as an ASCII tree
// fragment (in the style of the `tree` CLI), with links relative to rootDir.
// Directories containing no markdown files (directly or nested) are omitted.
// When dir is below rootDir, a ".." entry linking to the top-level served
// directory is prepended.
func buildTree(dir, rootDir string) (string, error) {
	if _, err := os.Stat(dir); err != nil {
		return "", err
	}
	var b bytes.Buffer
	b.WriteString("<pre class=\"tree-ascii\">")
	if filepath.Clean(dir) != filepath.Clean(rootDir) {
		b.WriteString("<a href=\"/\" title=\"top level\">..</a>\n")
	}
	lines := treeLines(dir, rootDir, "")
	if lines == "" {
		lines = "(no markdown files)\n"
	}
	b.WriteString(lines)
	b.WriteString("</pre>")
	return b.String(), nil
}

// treeLines recursively builds the ASCII tree body for dir, prefixing each
// line with prefix (the accumulated "│   "/"    " indentation from parents).
func treeLines(dir, rootDir, prefix string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}

	var visible []os.DirEntry
	for _, e := range entries {
		name := e.Name()
		if len(name) > 0 && name[0] == '.' {
			continue
		}
		if e.IsDir() {
			if hasMarkdownDeep(filepath.Join(dir, name)) {
				visible = append(visible, e)
			}
		} else if isMarkdown(name) {
			visible = append(visible, e)
		}
	}

	var b bytes.Buffer
	for i, e := range visible {
		last := i == len(visible)-1
		connector := "├── "
		childPrefix := prefix + "│   "
		if last {
			connector = "└── "
			childPrefix = prefix + "    "
		}
		full := filepath.Join(dir, e.Name())
		rel, err := filepath.Rel(rootDir, full)
		if err != nil {
			continue
		}
		href := "/" + filepath.ToSlash(rel)
		name := htmlesc.EscapeString(e.Name())
		if e.IsDir() {
			fmt.Fprintf(&b, "%s%s<a href=\"%s/\">%s/</a>\n", prefix, connector, href, name)
			b.WriteString(treeLines(full, rootDir, childPrefix))
		} else {
			fmt.Fprintf(&b, "%s%s<a href=\"%s\">%s</a>\n", prefix, connector, href, name)
		}
	}
	return b.String()
}

// hasMarkdownDeep reports whether dir contains a .md file, directly or in
// any non-hidden subdirectory.
func hasMarkdownDeep(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if len(name) > 0 && name[0] == '.' {
			continue
		}
		full := filepath.Join(dir, name)
		if e.IsDir() {
			if hasMarkdownDeep(full) {
				return true
			}
		} else if isMarkdown(name) {
			return true
		}
	}
	return false
}

// isMarkdown reports whether the given file name or path is a markdown file.
func isMarkdown(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".md")
}

// resolve maps a request path to a filesystem path under rootDir, reporting
// false if the path escapes the served directory.
func resolve(urlPath string) (string, bool) {
	root := filepath.Clean(rootDir)
	full := filepath.Join(root, filepath.FromSlash(path.Clean("/"+urlPath)))
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return full, true
}

// indexFile returns the path to index.md or README.md inside dir, or "".
func indexFile(dir string) string {
	for _, name := range []string{"index.md", "README.md"} {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// fsPathFor maps a request path to the file whose modification time the poller
// should watch (the index file or directory in directory mode). It reports
// false if the path escapes the served directory.
func fsPathFor(urlPath string) (string, bool) {
	if !dirMode {
		return filePath, true
	}
	p, ok := resolve(urlPath)
	if !ok {
		return "", false
	}
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		if idx := indexFile(p); idx != "" {
			return idx, true
		}
	}
	return p, true
}

func renderListing(w http.ResponseWriter, dir, urlPath string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		http.Error(w, "Error reading directory", http.StatusInternalServerError)
		return
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "# %s\n\n", filepath.Base(dir))
	for _, e := range entries {
		if !e.IsDir() && isMarkdown(e.Name()) {
			fmt.Fprintf(&b, "- [%s](%s)\n", e.Name(), e.Name())
		}
	}
	var mod int64
	if info, err := os.Stat(dir); err == nil {
		mod = info.ModTime().UnixNano()
	}
	render(w, b.Bytes(), filepath.Base(dir), urlPath, mod)
}

func renderFile(w http.ResponseWriter, fsPath, urlPath string) {
	content, err := os.ReadFile(fsPath)
	if err != nil {
		http.Error(w, "Error reading file", http.StatusInternalServerError)
		return
	}
	info, err := os.Stat(fsPath)
	if err != nil {
		http.Error(w, "Error getting file info", http.StatusInternalServerError)
		return
	}
	render(w, content, filepath.Base(fsPath), urlPath, info.ModTime().UnixNano())
}

func render(w http.ResponseWriter, content []byte, title, urlPath string, lastMod int64) {
	var htmlBuf bytes.Buffer
	if err := md.Convert(content, &htmlBuf); err != nil {
		http.Error(w, "Error rendering markdown", http.StatusInternalServerError)
		return
	}
	data := PageData{
		Title:        title,
		Content:      template.HTML(htmlBuf.Bytes()),
		Path:         urlPath,
		LastModified: lastMod,
		Watch:        true,
		DirMode:      dirMode,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.Execute(w, data); err != nil {
		http.Error(w, "Error executing template", http.StatusInternalServerError)
	}
}
