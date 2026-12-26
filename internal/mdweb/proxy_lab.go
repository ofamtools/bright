package mdweb

import (
	"html/template"
	"net/http"
	"net/url"
)

const proxyLabJS = `
for (const field of document.querySelectorAll('[data-preview]')) {
  const select = field.querySelector('select');
  const frame = field.querySelector('iframe');
  const status = field.querySelector('output');
  let controller;
  const preview = async () => {
    controller?.abort();
    controller = new AbortController();
    const signal = controller.signal;
    status.textContent = '';
    // A new iframe keeps the sandbox of each navigation attached only to
    // that document, including while an isolated route is resolving.
    const next = document.createElement('iframe');
    next.title = frame.title;
    next.referrerPolicy = 'no-referrer';
    next.setAttribute('sandbox', 'allow-scripts allow-forms allow-popups');
    const selected = select.selectedOptions[0];
    const src = new URL(selected.value, location.href);
    if (selected.dataset.isolated) {
      try {
        src.searchParams.set('format', 'json');
        const response = await fetch(src, {signal});
        if (!response.ok) throw new Error('route unavailable');
        const {proxyUrl, isolatedOrigin} = await response.json();
        const isolated = new URL(proxyUrl);
        if (!isolatedOrigin || isolated.origin === location.origin || !/^https?:$/.test(isolated.protocol)) {
          throw new Error('expected a separate proxy origin');
        }
        next.sandbox.add('allow-same-origin');
        next.src = isolated.href;
      } catch (_) {
        if (!signal.aborted) status.textContent = 'Could not open the isolated proxy origin.';
        return;
      }
    } else {
      next.src = src.href;
    }
    if (signal.aborted) return;
    field.querySelector('iframe').replaceWith(next);
  };
  select.addEventListener('change', preview);
  preview();
}
`

type proxyLabStrategy struct {
	Name, Label string
	Isolated    bool
}

var proxyLabStrategies = []proxyLabStrategy{
	{"classic", "Classic proxy", false},
	{"static", "Static HTML", false},
	{"origin", "Ephemeral port", true},
	{"site", "Path prefix", false},
	{"sub", "Localhost subdomain", true},
	{"shim", "Fetch and XHR shim", false},
	{"sw", "Service worker", true},
	{"render", "Rendered DOM", false},
	{"shot", "Screenshot", false},
}

var proxyLabTemplate = template.Must(template.New("proxy lab").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Proxy strategy lab</title><link rel="stylesheet" href="{{.Base}}/static/app.css"></head>
<body class="md-document">
<header class="topbar"><div class="topbar-inner"><strong>Proxy strategy lab</strong></div></header>
<main class="md-shell">
<form method="get"><label>Upstream URL <input type="url" name="url" value="{{.Target}}" class="file-picker" required></label> <button class="bar-btn">Compare</button></form>
{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}
{{if .Routes}}
<p>{{.Host}} · {{if .Matched}}Matching <code>proxy_headers.json</code> rule. Applied header names{{if .Headers}} <code>{{.Headers}}</code>{{else}} none{{end}}.{{else}}No matching <code>proxy_headers.json</code> rule.{{end}}</p>
<nav aria-label="Proxy strategies">{{range .Routes}}<a class="bar-btn" href="{{.URL}}" target="_blank" rel="noopener noreferrer">{{.Name}} · {{.Label}}</a> {{end}}</nav>
<table width="100%" aria-label="Side-by-side previews"><tr>{{range $default := .Defaults}}<td width="50%" data-preview>
<label>Strategy <select class="file-picker">{{range $.Routes}}<option value="{{.URL}}" {{if .Isolated}}data-isolated="true"{{end}} {{if eq .Name $default}}selected{{end}}>{{.Name}}</option>{{end}}</select></label>
<output role="status"></output><iframe title="Strategy preview" width="100%" height="540" sandbox="allow-scripts allow-forms allow-popups" referrerpolicy="no-referrer"></iframe>
</td>{{end}}</tr></table>
<script>{{.Script}}</script>
{{end}}
</main></body></html>`))

func (h *Handler) handleProxyLab(w http.ResponseWriter, r *http.Request) {
	if !proxyAllowMethod(w, r, "GET, HEAD") {
		return
	}
	type labRoute struct {
		proxyLabStrategy
		URL string
	}
	data := struct {
		Base, Target, Host, Headers, Error string
		Matched                            bool
		Routes                             []labRoute
		Defaults                           []string
		Script                             template.JS
	}{
		Base: h.basePath, Target: r.URL.Query().Get("url"),
		Defaults: []string{"classic", "static"}, Script: template.JS(proxyLabJS),
	}
	status := http.StatusOK
	if data.Target != "" {
		target, err := parseProxyTarget(data.Target)
		if err != nil {
			data.Error, status = err.Error(), http.StatusBadRequest
		} else {
			data.Host = target.Hostname()
			headers := proxyHeadersForHost(h.activeProxyHeaders(), data.Host)
			data.Matched, data.Headers = headers != nil, proxyHeaderNames(headers)
			query := "?url=" + url.QueryEscape(target.String())
			for _, strategy := range proxyLabStrategies {
				route := h.basePath + "/proxy"
				if strategy.Name != "classic" {
					route += "/" + strategy.Name
				}
				data.Routes = append(data.Routes, labRoute{strategy, route + query})
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = proxyLabTemplate.Execute(w, data)
	}
}
