package main

import (
	"bytes"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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
    </style>
</head>
<body>
    <article class="markdown-body">
        {{.Content}}
    </article>
    {{if .Watch}}
    <script>
        const initialLastModified = {{.LastModified}};
        setInterval(() => {
            fetch('/poll')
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
	LastModified int64
	Watch        bool
}

func main() {
	flag.Parse()

	if flag.NArg() < 1 {
		fmt.Fprintf(os.Stderr, "Usage: %s [options] <markdown-file>\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "Options:\n")
		flag.PrintDefaults()
		os.Exit(1)
	}

	filePath = flag.Arg(0)
	fileName = filepath.Base(filePath)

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
	var err error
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

	addr := fmt.Sprintf(":%d", *port)
	fmt.Printf("Serving %s at http://localhost%s\n", filePath, addr)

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
	content, err := os.ReadFile(filePath)
	if err != nil {
		http.Error(w, "Error reading file", http.StatusInternalServerError)
		return
	}

	info, err := os.Stat(filePath)
	if err != nil {
		http.Error(w, "Error getting file info", http.StatusInternalServerError)
		return
	}

	var htmlBuf bytes.Buffer
	if err := md.Convert(content, &htmlBuf); err != nil {
		http.Error(w, "Error rendering markdown", http.StatusInternalServerError)
		return
	}

	data := PageData{
		Title:        fileName,
		Content:      template.HTML(htmlBuf.Bytes()),
		LastModified: info.ModTime().UnixNano(),
		Watch:        true,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.Execute(w, data); err != nil {
		http.Error(w, "Error executing template", http.StatusInternalServerError)
		return
	}
}

func pollHandler(w http.ResponseWriter, r *http.Request) {
	info, err := os.Stat(filePath)
	if err != nil {
		http.Error(w, "Error getting file info", http.StatusInternalServerError)
		return
	}
	fmt.Fprintf(w, "%d", info.ModTime().UnixNano())
}
