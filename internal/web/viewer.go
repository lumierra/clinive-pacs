package web

import (
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ViewerHandler melayani port viewer: file OHIF + app-config.js + DICOMweb di origin yang sama,
// sehingga cookie login dashboard (port lain, host sama) ikut terpakai tanpa CORS.
func (s *Server) ViewerHandler() http.Handler {
	mux := http.NewServeMux()
	s.registerDicomWeb(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /app-config.js", s.ohifConfig)
	mux.HandleFunc("GET /", s.ohifStatic)
	return s.recoverer(securityHeaders(mux))
}

const ohifConfigJS = `window.config = {
  routerBasename: '/',
  extensions: [],
  modes: [],
  customizationService: {},
  showStudyList: false,
  maxNumberOfWebWorkers: 3,
  showWarningMessageForCrossOrigin: false,
  showCPUFallbackMessage: true,
  showLoadingIndicator: true,
  strictZSpacingForVolumeViewport: true,
  investigationalUseDialog: { option: 'never' },
  maxNumRequests: { interaction: 100, thumbnail: 5, prefetch: 10 },
  showErrorDetails: 'production',
  defaultDataSourceName: 'bridge',
  dataSources: [{
    namespace: '@ohif/extension-default.dataSourcesModule.dicomweb',
    sourceName: 'bridge',
    configuration: {
      friendlyName: 'Bridge Radiologi',
      name: 'bridge',
      qidoRoot: window.location.origin + '/dicomweb',
      wadoRoot: window.location.origin + '/dicomweb',
      wadoUriRoot: window.location.origin + '/dicomweb/wado',
      qidoSupportsIncludeField: false,
      imageRendering: 'wadouri',
      thumbnailRendering: 'wadouri',
      enableStudyLazyLoad: true,
      supportsFuzzyMatching: false,
      supportsWildcard: false,
      supportsReject: false,
      supportsStow: false,
      omitQuotationForMultipartRequest: true,
      bulkDataURI: { enabled: false },
    },
  }],
  httpErrorHandler: error => {
    if (error && error.status === 401) {
      window.location.href = %q + '/login?next=' + encodeURIComponent(window.location.href);
    }
  },
};
`

func (s *Server) ohifConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(strings.Replace(ohifConfigJS, "%q", jsString(s.Core.Cfg.PublicURL), 1)))
}

func jsString(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", "", "<", `\x3c`).Replace(v) + "'"
}

// ohifStatic menyajikan build OHIF; rute aplikasi (/viewer, dll.) jatuh ke index.html.
// index.html hanya untuk user yang sudah login.
func (s *Server) ohifStatic(w http.ResponseWriter, r *http.Request) {
	root := s.Core.Cfg.OHIFDir
	clean := path.Clean("/" + r.URL.Path)
	file := filepath.Join(root, filepath.FromSlash(clean))
	if info, err := os.Stat(file); err != nil || info.IsDir() || clean == "/index.html" {
		// SPA: halaman aplikasi
		if _, ok := s.getSession(r); !ok {
			next := s.Core.Cfg.ViewerURL + r.URL.RequestURI()
			http.Redirect(w, r, s.Core.Cfg.PublicURL+"/login?next="+url.QueryEscape(next), http.StatusSeeOther)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.serveMaybeGzip(w, r, filepath.Join(root, "index.html"))
		return
	}
	// aset statis ber-hash: aman di-cache lama
	w.Header().Set("Cache-Control", "public, max-age=86400")
	s.serveMaybeGzip(w, r, file)
}

// serveMaybeGzip mengirim versi .gz yang sudah ada bila browser mendukung.
func (s *Server) serveMaybeGzip(w http.ResponseWriter, r *http.Request, file string) {
	if ct := mime.TypeByExtension(filepath.Ext(file)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Add("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		if _, err := os.Stat(file + ".gz"); err == nil {
			w.Header().Set("Content-Encoding", "gzip")
			http.ServeFile(w, r, file+".gz")
			return
		}
	}
	http.ServeFile(w, r, file)
}
