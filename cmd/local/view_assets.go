package main

import "html/template"

const batchCSS = `
.local-hero.workspace-hero { grid-template-columns: minmax(0,1fr); }
.local-intro { min-inline-size: 0; }
.local-filter { display:grid; grid-template-columns:minmax(0,1fr) auto; align-items:end; gap:.45rem; margin-block-start:.75rem; }
.local-filter label { display:grid; gap:.25rem; }
.local-filter select { font:inherit; color:var(--ink); background:var(--surface); border:1px solid var(--border); border-radius:.6rem; min-block-size:2.55rem; padding:.45rem .7rem; }
.local-record { text-decoration:none; }
.local-record[aria-current] { color:var(--accent); }
.local-records li:has([aria-current]) { border-color:#b7d2bd; background:var(--accent-soft); }
.local-detail { overflow-wrap:anywhere; min-inline-size:0; }
.local-path { margin-block:.5rem; }
.local-tabs a { display:inline-flex; align-items:center; min-block-size:2.55rem; border:1px solid var(--border); border-radius:.65rem; padding:.4rem .65rem; text-decoration:none; }
.local-tabs a[aria-current] { background:var(--accent-soft); }
.local-result { min-inline-size:0; }
.local-result pre { margin:0; padding:1rem; white-space:pre-wrap; overflow-wrap:anywhere; max-block-size:32rem; overflow:auto; }
.local-task-form { display:block; }
.local-pagination .page-controls a { color:var(--accent); border-radius:.42rem; }
.local-pagination .page-controls [aria-disabled] { color:var(--muted); opacity:.52; }
.local-pagination #orders-page { inline-size:3.3rem; }
@media (pointer:coarse) {
  .local-filter :is(button,select), .local-task-form button, .local-tabs a { min-block-size:3rem; }
}
`

var batchPage = template.Must(template.New("batch").Funcs(template.FuncMap{"pageURL": batchURL}).Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>VREC · 本地录音工作台</title>
<link rel="stylesheet" href="/style.css">
<link rel="stylesheet" href="/local.css">
</head>
<body>
<header class="topbar">
  <div class="topbar-inner">
    <a class="brand" href="/"><span class="mark" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i></span>VREC<span class="brand-detail">本地工作台</span></a>
  </div>
</header>
<main>
  <div class="workspace-hero local-hero">
    <div class="intro local-intro">
      <h1>本地录音</h1>
      <p>选择已导入的录音，开始转写或查看结果。</p>
    </div>
  </div>
  <div class="layout">
    <section class="card library" aria-labelledby="batch-title">
      <div class="section-head">
        <h2 id="batch-title">录音列表</h2>
        <a href="" class="quiet">刷新状态</a>
      </div>
      <search>
        <form class="local-filter" method="get" action="/" aria-label="筛选录音">
          <label for="status">任务状态
            <select id="status" name="status">{{range .Options}}<option value="{{.Value}}"{{if eq .Value $.Status}} selected{{end}}>{{.Label}}</option>{{end}}</select>
          </label>
          <button class="secondary" type="submit">筛选</button>
        </form>
      </search>
      <ul class="orders local-records">
        {{range .Rows}}
        <li>
          <span class="order-file-mark" aria-hidden="true"></span>
          <a class="order-open local-record" href="{{pageURL $.Status $.Page .ID -1}}"{{if and $.Selected (eq $.Selected.ID .ID)}} aria-current="true"{{end}}>
            <strong class="order-name">{{.Name}}</strong>
            <span class="status-pill" data-status="{{.State}}">{{.Status}}</span>
            <span class="order-meta">{{.Updated}}</span>
          </a>
        </li>
        {{else}}<li>当前没有录音</li>{{end}}
      </ul>
      {{if gt .TotalPages 1}}
      <nav id="orders-pagination" class="local-pagination" aria-label="录音列表分页">
        <p class="hint">第 {{.Page}} / {{.TotalPages}} 页 · 共 {{.Total}} 条</p>
        <div class="page-controls">
          {{if gt .Page 1}}
          <a class="icon-button page-arrow page-start page-edge" href="{{pageURL .Status 1 0 -1}}" aria-label="首页"></a>
          <a class="icon-button page-arrow page-start" href="{{pageURL .Status .Previous 0 -1}}" aria-label="上一页"></a>
          {{else}}
          <span class="icon-button page-arrow page-start page-edge" role="link" aria-label="首页" aria-disabled="true"></span>
          <span class="icon-button page-arrow page-start" role="link" aria-label="上一页" aria-disabled="true"></span>
          {{end}}
          <form id="orders-jump" method="get" action="/" aria-labelledby="local-page-label">
            <input type="hidden" name="status" value="{{.Status}}">
            <label id="local-page-label" class="visually-hidden" for="orders-page">页码</label>
            <input id="orders-page" name="page" type="number" min="1" max="{{.TotalPages}}" step="1" value="{{.Page}}" enterkeyhint="go" required>
            <button class="icon-button page-submit" type="submit" aria-label="跳转"><span aria-hidden="true">↵</span></button>
          </form>
          {{if lt .Page .TotalPages}}
          <a class="icon-button page-arrow page-end" href="{{pageURL .Status .Next 0 -1}}" aria-label="下一页"></a>
          <a class="icon-button page-arrow page-end page-edge" href="{{pageURL .Status .TotalPages 0 -1}}" aria-label="末页"></a>
          {{else}}
          <span class="icon-button page-arrow page-end" role="link" aria-label="下一页" aria-disabled="true"></span>
          <span class="icon-button page-arrow page-end page-edge" role="link" aria-label="末页" aria-disabled="true"></span>
          {{end}}
        </div>
      </nav>
      {{end}}
    </section>
    <section class="card viewer local-detail" aria-labelledby="batch-detail-title">
      <h2 id="batch-detail-title">录音详情</h2>
      {{with .Selected}}
      <p class="feedback"><strong>{{.Name}}</strong> <span class="status-pill" data-status="{{.State}}">{{.Status}}</span></p>
      <p class="quiet local-path">{{.Path}}</p>
      {{if .Failure}}<p class="feedback error">{{.Failure}}</p>{{end}}
      {{if or .Start .Cancel}}
      <div class="actions">
        <form class="local-task-form" method="post" action="/tasks/{{.ID}}/{{if .Cancel}}cancel{{else}}start{{end}}" aria-labelledby="task-action">
          <input type="hidden" name="csrf" value="{{$.CSRF}}">
          <input type="hidden" name="status" value="{{$.Status}}">
          <input type="hidden" name="page" value="{{$.Page}}">
          {{if .Cancel}}<button class="secondary" type="submit" id="task-action">取消任务</button>
          {{else}}<button class="primary" type="submit" id="task-action">开始转写</button>{{end}}
        </form>
      </div>
      {{end}}
      {{if .Artifacts}}
      <nav class="actions local-tabs" aria-label="转写产物">
        {{range .Artifacts}}<a class="secondary" href="{{pageURL $.Status $.Page $.Selected.ID .Kind}}"{{if and $.HasPreview (eq $.PreviewKind .Kind)}} aria-current="page"{{end}}>{{.Label}}</a>{{end}}
      </nav>
      {{end}}
      {{if $.HasPreview}}
      <div class="viewer-result-panel local-result">
        <div class="viewer-result-tools">
          {{if $.Truncated}}<p class="hint">长内容仅显示前 128 KiB</p>{{end}}
          <a href="/files/{{.ID}}/{{$.PreviewKind}}" download>下载全文</a>
        </div>
        <pre tabindex="0">{{$.Preview}}</pre>
      </div>
      {{end}}
      {{else}}<p class="feedback">选择一条录音查看路径、状态或结果。</p>{{end}}
    </section>
  </div>
</main>
</body>
</html>`))
