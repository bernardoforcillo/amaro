package amaro

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

// StaticConfig configures StaticHandler.
type StaticConfig struct {
	// Root is the file system to serve from, such as os.DirFS("public") or
	// an embed.FS. It is required.
	Root fs.FS

	// Prefix is the URL path prefix to strip from the request path before
	// looking the file up, such as "/static". A leading slash is added and
	// trailing slashes are removed. Paths that do not start with Prefix are
	// looked up unchanged.
	Prefix string

	// Index is the file served for a directory (default: "index.html").
	Index string

	// Browse is reserved for directory listings, which are not implemented
	// yet: when true, a directory without an index file returns 403
	// Forbidden instead of 404 (default: false).
	Browse bool

	// SPA enables single-page-app mode: a path that does not exist serves
	// the root Index file instead of 404, so client-side routes load the
	// app (default: false).
	SPA bool

	// ModifyResponse, if set, is called before every file lookup, for
	// example to set Cache-Control or other response headers.
	ModifyResponse func(c *Context)
}

// StaticHandler returns a Handler that serves files from config.Root,
// mapping the request path (minus config.Prefix) to a file. Register it on
// a wildcard route, such as "/static/*filepath", for GET and HEAD.
//
// Paths are cleaned before the lookup, and fs.FS rejects ".." elements, so
// requests cannot escape Root. Files are sent with http.ServeContent, which
// sets Content-Type from the extension and handles Range and conditional
// requests; the files Root returns must implement io.Seeker (os.DirFS,
// embed.FS and fstest.MapFS files do). A missing file returns a 404
// *HTTPError unless config.SPA is set.
func StaticHandler(config StaticConfig) Handler {
	if config.Index == "" {
		config.Index = "index.html"
	}

	// Normalize prefix
	if config.Prefix != "" {
		if config.Prefix[0] != '/' {
			config.Prefix = "/" + config.Prefix
		}
		config.Prefix = strings.TrimRight(config.Prefix, "/")
	}

	return func(c *Context) error {
		if config.ModifyResponse != nil {
			config.ModifyResponse(c)
		}

		urlPath := c.Request.URL.Path
		filepath := urlPath
		if config.Prefix != "" {
			if strings.HasPrefix(filepath, config.Prefix) {
				filepath = filepath[len(config.Prefix):]
			}
		}

		// Clean the path into an fs.FS name: no leading slash, and "." for
		// the root directory (fs.FS rejects the empty name).
		filepath = strings.TrimPrefix(path.Clean("/"+filepath), "/")
		if filepath == "" {
			filepath = "."
		}

		// Try to open file
		f, err := config.Root.Open(filepath)
		if err != nil {
			// File not found or other error
			if os.IsNotExist(err) {
				if config.SPA {
					return serveFile(c, config.Root, config.Index)
				}
				// Return 404 error
				return NewHTTPError(http.StatusNotFound, "File Not Found").SetInternal(err)
			}
			return err
		}
		defer f.Close()

		stat, err := f.Stat()
		if err != nil {
			return err
		}

		if stat.IsDir() {
			// Check for index file
			indexFunc := func() error {
				indexPath := path.Join(filepath, config.Index)
				indexFile, err := config.Root.Open(indexPath)
				if err == nil {
					defer indexFile.Close()
					indexStat, err := indexFile.Stat()
					if err == nil {
						return serveContent(c, config.Index, indexStat.ModTime(), indexFile)
					}
				}
				return err
			}

			if err := indexFunc(); err == nil {
				return nil
			}

			if config.Browse {
				// TODO: Implement directory listing
				// For now fallback to 403
				return NewHTTPError(http.StatusForbidden, "Directory Listing Forbidden")
			}

			if config.SPA {
				return serveFile(c, config.Root, config.Index)
			}

			return NewHTTPError(http.StatusNotFound, "File Not Found")
		}

		return serveContent(c, stat.Name(), stat.ModTime(), f)
	}
}

func serveFile(c *Context, fsys fs.FS, name string) error {
	f, err := fsys.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	return serveContent(c, stat.Name(), stat.ModTime(), f)
}

func serveContent(c *Context, name string, modtime time.Time, content fs.File) error {
	rs, ok := content.(io.ReadSeeker)
	if !ok {
		return fmt.Errorf("file does not support seeking")
	}

	http.ServeContent(c.Writer, c.Request, name, modtime, rs)
	return nil
}
