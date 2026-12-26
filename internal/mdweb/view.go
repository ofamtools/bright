package mdweb

import (
	"io"
	"net/http"
)

func (h *Handler) handleView(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	fileParam := r.URL.Query().Get("file")
	if fileParam == "" {
		fileParam = h.pickDefaultFile()
		if target := h.defaultFilesURL(fileParam); target != "" {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
	}
	if fileParam == "" {
		h.renderIndexResponse(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	doc, err := h.loadDocument(fileParam)
	if err != nil {
		writeHTTPError(w, err)
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	query, custom := h.assetPageOptions()
	_, _ = io.WriteString(w, RenderFullPage(PageRenderOptions{
		IR: doc.ir, Source: doc.source, Files: h.filesForDocument(doc),
		RootLabel: h.rootLabel(), BasePath: h.basePath, AbsolutePath: doc.absPath,
		AssetQuery: query, CustomStylesheet: custom,
		PairedHTML: h.pairedHTMLForDoc(doc.absPath), DisableSideBySide: h.cfg.DisableSideBySide, DisableSideBySideProxy: h.cfg.DisableSideBySideProxy,
		DisableSideBySideProxyBar: h.cfg.DisableSideBySideProxyBar, SideBySideProxyMode: h.cfg.SideBySideProxyMode,
	}))
}
