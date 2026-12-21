package export

import (
	"encoding/json"
	"fmt"
	"html"
	"path/filepath"
	"strings"

	"github.com/inclaro/concordia/internal/canonjson"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/diffs"
	"github.com/inclaro/concordia/internal/exceptions"
	"github.com/inclaro/concordia/internal/fsutil"
	"github.com/inclaro/concordia/internal/prove"
	"github.com/inclaro/concordia/internal/reporting"
)

const (
	defaultPortalTitle = "Concordia Architecture Audit Portal"
	portalSchemaVer    = "1.0"
	percentMultiplier  = 100.0

	portalHTMLHeadPrefix = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>`

	portalHTMLHeaderPrefix = `</title>
<style>
:root{--bg:#0d1117;--surface:#161b22;--border:#30363d;--text:#e6edf3;--muted:#8b949e;--accent:#58a6ff;--ok:#3fb950;--warn:#d29922;--bad:#f85149}
*{box-sizing:border-box}
body{margin:0;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif;background:var(--bg);color:var(--text);line-height:1.5}
header{padding:20px 28px;border-bottom:1px solid var(--border);display:flex;justify-content:space-between;align-items:center;gap:16px;flex-wrap:wrap}
header h1{margin:0;font-size:18px;font-weight:600}
.meta{color:var(--muted);font-size:13px}
main{max-width:1200px;margin:0 auto;padding:24px 28px}
.kpis{display:grid;grid-template-columns:repeat(auto-fit,minmax(160px,1fr));gap:12px;margin-bottom:20px}
.kpi{background:var(--surface);border:1px solid var(--border);border-radius:8px;padding:14px}
.kpi .label{font-size:12px;color:var(--muted);text-transform:uppercase;letter-spacing:.04em}
.kpi .val{font-size:24px;font-weight:600;margin-top:4px}
.tabs{display:flex;gap:8px;border-bottom:1px solid var(--border);margin-bottom:16px;flex-wrap:wrap}
.tab{background:none;border:none;color:var(--muted);padding:10px 14px;cursor:pointer;font-size:14px;border-bottom:2px solid transparent}
.tab.active{color:var(--text);border-bottom-color:var(--accent);font-weight:600}
.toolbar{display:flex;justify-content:space-between;align-items:center;margin-bottom:12px;gap:12px}
input[type="search"]{background:var(--surface);border:1px solid var(--border);color:var(--text);padding:8px 12px;border-radius:6px;width:320px;max-width:100%}
table{width:100%;border-collapse:collapse;background:var(--surface);border:1px solid var(--border);border-radius:8px;overflow:hidden;font-size:13px}
th,td{text-align:left;padding:10px 12px;border-bottom:1px solid var(--border);vertical-align:top}
th{color:var(--muted);font-weight:600;font-size:12px;text-transform:uppercase}
tr:last-child td{border-bottom:none}
.badge{display:inline-block;padding:2px 8px;border-radius:12px;font-size:12px;font-weight:600}
.ok{background:rgba(63,185,80,.15);color:var(--ok)}
.warn{background:rgba(210,153,34,.15);color:var(--warn)}
.bad{background:rgba(248,81,73,.15);color:var(--bad)}
.neutral{background:rgba(139,148,158,.15);color:var(--muted)}
code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px}
.empty{padding:28px;text-align:center;color:var(--muted);background:var(--surface);border:1px solid var(--border);border-radius:8px}
</style>
</head>
<body>
<header>
  <div>
    <h1>`

	portalHTMLBodyPrefix = `</h1>
    <div class="meta" id="meta">Static CI-publishable architecture conformance portal</div>
  </div>
  <div id="verdict-pill"></div>
</header>
<main>
  <section class="kpis" id="kpis"></section>
  <nav class="tabs" id="tabs">
    <button class="tab active" data-tab="findings">Findings</button>
    <button class="tab" data-tab="graph">Architecture Graph</button>
    <button class="tab" data-tab="stats">Rule Health</button>
    <button class="tab" data-tab="witnesses">Behavioral Witnesses</button>
    <button class="tab" data-tab="proofs">Guardrail Proofs</button>
  </nav>
  <div class="toolbar">
    <input id="filter" type="search" placeholder="Filter by rule, node, file, or status...">
    <span class="meta" id="row-count"></span>
  </div>
  <section id="panel"></section>
</main>
<script>window.__CONCORDIA_DATA__ = `

	portalHTMLScriptTail = `;</script>
<script>
(function(){
  var data = window.__CONCORDIA_DATA__ || {};
  var activeTab = 'findings';
  var query = '';
  function esc(s){return String(s==null?'':s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;');}
  function badge(text, cls){return '<span class="badge '+cls+'">'+esc(text)+'</span>';}
  function clsFor(v){
    v = String(v||'').toLowerCase();
    if(v==='pass'||v==='healthy'||v==='conforming'||v==='proven') return 'ok';
    if(v==='warning'||v==='warn'||v==='medium'||v==='noisy'||v==='high-unknown'||v==='weak'||v==='waived'||v==='baselined') return 'warn';
    if(v==='violation'||v==='error'||v==='high'||v==='contradiction'||v==='undeclared'||v==='active') return 'bad';
    return 'neutral';
  }
  function renderHeader(){
    var s = data.summary || {};
    document.getElementById('verdict-pill').innerHTML = badge(s.verdict||'unknown', clsFor(s.verdict));
    if(data.generatedAt){ document.getElementById('meta').textContent = 'Generated ' + data.generatedAt + ' • Offline static portal'; }
    var cards = [
      ['Coverage', (Number(s.coveragePercent||0)).toFixed(1)+'%'],
      ['Active Findings', s.activeFindings||0],
      ['Observed Pairs', s.observedPairs||0],
      ['Noisy Rules', s.noisyRuleCount||0],
      ['Witnesses', s.witnessCount||0],
      ['Proven Rules', s.provenRules||0]
    ];
    if(s.intentCoverage){
      var nodes = s.intentCoverage.nodes || {};
      var rels = s.intentCoverage.relationships || {};
      var icTotal = Number(nodes.total||0) + Number(rels.total||0);
      var icRatified = Number(nodes.ratified||0) + Number(rels.ratified||0);
      var icPct = icTotal > 0 ? (icRatified / icTotal * 100) : 0;
      cards.push(['Ratified Intent', icPct.toFixed(1)+'%']);
    }
    document.getElementById('kpis').innerHTML = cards.map(function(c){
      return '<div class="kpi"><div class="label">'+esc(c[0])+'</div><div class="val">'+esc(c[1])+'</div></div>';
    }).join('');
  }
  function matches(obj){
    if(!query) return true;
    return JSON.stringify(obj).toLowerCase().indexOf(query) !== -1;
  }
  function renderTable(headers, rows){
    document.getElementById('row-count').textContent = rows.length + ' row(s)';
    if(!rows.length){ return '<div class="empty">No matching entries.</div>'; }
    var head = '<thead><tr>'+headers.map(function(h){return '<th>'+esc(h)+'</th>';}).join('')+'</tr></thead>';
    var body = '<tbody>'+rows.map(function(r){return '<tr>'+r.map(function(c){return '<td>'+c+'</td>';}).join('')+'</tr>';}).join('')+'</tbody>';
    return '<table>'+head+body+'</table>';
  }
  function renderPanel(){
    var run = data.run || {};
    var panel = document.getElementById('panel');
    if(activeTab==='findings'){
      var rows = (run.findings||[]).filter(matches).map(function(f){
        var loc = f.location ? (f.location.path + ':' + f.location.line) : '-';
        return ['<code>'+esc(f.ruleId)+'</code>', badge(f.disposition||'active', clsFor(f.disposition||'active')), esc(f.message), '<code>'+esc(loc)+'</code>'];
      });
      panel.innerHTML = renderTable(['Rule','Disposition','Message','Location'], rows);
    } else if(activeTab==='graph'){
      var pairs = (run.reconciliation||[]).filter(matches).map(function(p){
        return ['<code>'+esc(p.from)+'</code>','<code>'+esc(p.to)+'</code>', badge(p.classification, clsFor(p.classification)), esc(p.edgeCount||0)];
      });
      panel.innerHTML = renderTable(['From Node','To Node','Classification','Edges'], pairs);
    } else if(activeTab==='stats'){
      var rules = ((data.stats||{}).rules||[]).filter(matches).map(function(r){
        return ['<code>'+esc(r.ruleId)+'</code>', badge(r.status, clsFor(r.status)), esc(r.active), esc(r.baselined), esc(r.waived), esc(r.unknownRuns), (Number(r.effectiveFpRate||0)*100).toFixed(1)+'%'];
      });
      panel.innerHTML = renderTable(['Rule','Status','Active','Baselined','Waived','Unknown','Effective FP'], rules);
    } else if(activeTab==='witnesses'){
      var wits = (data.witnesses||[]).filter(matches).map(function(w){
        return ['<code>'+esc(w.id)+'</code>', badge(w.severity, clsFor(w.severity)), esc(w.kind), esc(w.summary), '<code>'+esc(w.ratifyCommand)+'</code>'];
      });
      panel.innerHTML = renderTable(['Witness','Severity','Kind','Summary','Ratify Command'], wits);
    } else {
      var proofs = ((data.proofCard||{}).rules||[]).filter(matches).map(function(p){
        var muts = p.mutants || [];
        var killed = muts.filter(function(m){ return m.killed; }).length;
        return ['<code>'+esc(p.ruleId)+'</code>', badge(p.status, clsFor(p.status)), esc(muts.length), esc(killed), esc(p.reason||p.name||'-')];
      });
      panel.innerHTML = renderTable(['Rule','Status','Mutants','Killed','Detail'], proofs);
    }
  }
  document.getElementById('tabs').addEventListener('click', function(e){
    if(!e.target.dataset.tab) return;
    activeTab = e.target.dataset.tab;
    document.querySelectorAll('.tab').forEach(function(b){ b.classList.toggle('active', b.dataset.tab===activeTab); });
    renderPanel();
  });
  document.getElementById('filter').addEventListener('input', function(e){
    query = (e.target.value||'').trim().toLowerCase();
    renderPanel();
  });
  renderHeader();
  renderPanel();
})();
</script>
</body>
</html>
`
)

// SiteInput carries the artifacts embedded into a static, CI-publishable
// architecture audit portal.
type SiteInput struct {
	Run         *conformance.Run
	Stats       *reporting.StatsReport
	ProofCard   *prove.ProofCard
	Title       string
	GeneratedAt string
	Witnesses   []diffs.BehavioralWitness
}

// SiteSummary summarizes the exported portal metrics.
type SiteSummary struct {
	IntentCoverage  *conformance.IntentCoverage `json:"intentCoverage,omitempty"`
	Verdict         string                      `json:"verdict"`
	OutputDir       string                      `json:"outputDir"`
	TotalFindings   int                         `json:"totalFindings"`
	ActiveFindings  int                         `json:"activeFindings"`
	ObservedPairs   int                         `json:"observedPairs"`
	NoisyRuleCount  int                         `json:"noisyRuleCount"`
	ProvenRules     int                         `json:"provenRules"`
	WeakRules       int                         `json:"weakRules"`
	WitnessCount    int                         `json:"witnessCount"`
	CoveragePercent float64                     `json:"coveragePercent"`
}

type portalBundle struct {
	Run           *conformance.Run          `json:"run"`
	Stats         *reporting.StatsReport    `json:"stats"`
	ProofCard     *prove.ProofCard          `json:"proofCard,omitempty"`
	SchemaVersion string                    `json:"schemaVersion"`
	Title         string                    `json:"title"`
	GeneratedAt   string                    `json:"generatedAt,omitempty"`
	Witnesses     []diffs.BehavioralWitness `json:"witnesses"`
	Summary       SiteSummary               `json:"summary"`
}

type portalFile struct {
	value any
	name  string
}

// BuildSite writes a self-contained static HTML/CSS/JS audit portal and its
// JSON data files into outputDir so it can be published to GitHub Pages,
// GitLab Pages, S3, or served locally by `concordia ui`.
func BuildSite(outputDir string, input *SiteInput) (*SiteSummary, error) {
	bundleDoc := buildPortalBundle(outputDir, input)

	if err := writePortalDataFiles(outputDir, &bundleDoc); err != nil {
		return nil, err
	}

	if err := writePortalIndex(outputDir, &bundleDoc); err != nil {
		return nil, err
	}

	return &bundleDoc.Summary, nil
}

func buildPortalBundle(outputDir string, input *SiteInput) portalBundle {
	if input == nil {
		input = &SiteInput{}
	}

	run := defaultSiteRun(input.Run)
	stats := defaultSiteStats(input.Stats, run)
	witnesses := defaultSiteWitnesses(input.Witnesses)
	title := defaultSiteTitle(input.Title)

	doc := portalBundle{
		SchemaVersion: portalSchemaVer,
		Title:         title,
		GeneratedAt:   input.GeneratedAt,
		Run:           run,
		Stats:         stats,
		Witnesses:     witnesses,
		ProofCard:     input.ProofCard,
	}
	doc.Summary = buildSiteSummary(outputDir, &doc)

	return doc
}

func defaultSiteRun(run *conformance.Run) *conformance.Run {
	if run != nil {
		return run
	}

	return &conformance.Run{
		SchemaVersion:  conformance.ResultSchemaVersion,
		Rules:          []conformance.RuleResult{},
		Findings:       []conformance.Finding{},
		Reconciliation: []conformance.ReconciliationEntry{},
	}
}

func defaultSiteStats(stats *reporting.StatsReport, run *conformance.Run) *reporting.StatsReport {
	if stats != nil {
		return stats
	}

	computed := reporting.ComputeStats([]*conformance.Run{run}, reporting.DefaultFPThreshold)

	return &computed
}

func defaultSiteWitnesses(witnesses []diffs.BehavioralWitness) []diffs.BehavioralWitness {
	if witnesses != nil {
		return witnesses
	}

	return []diffs.BehavioralWitness{}
}

func defaultSiteTitle(title string) string {
	trimmed := strings.TrimSpace(title)
	if trimmed != "" {
		return trimmed
	}

	return defaultPortalTitle
}

func buildSiteSummary(outputDir string, doc *portalBundle) SiteSummary {
	active := countActiveFindings(doc.Run.Findings)
	verdict := resolveSiteVerdict(doc.Run, active)
	provenCount, weakCount := proofCardCounts(doc.ProofCard)

	return SiteSummary{
		IntentCoverage:  doc.Run.IntentCoverage,
		OutputDir:       filepath.ToSlash(outputDir),
		Verdict:         verdict,
		TotalFindings:   len(doc.Run.Findings),
		ActiveFindings:  active,
		ObservedPairs:   len(doc.Run.Reconciliation),
		CoveragePercent: computeCoveragePercent(doc.Run),
		NoisyRuleCount:  doc.Stats.NoisyRuleCount,
		ProvenRules:     provenCount,
		WeakRules:       weakCount,
		WitnessCount:    len(doc.Witnesses),
	}
}

func countActiveFindings(findings []conformance.Finding) int {
	active := 0

	for i := range findings {
		if isActiveDisposition(findings[i].Disposition) {
			active++
		}
	}

	return active
}

func isActiveDisposition(disp exceptions.Disposition) bool {
	switch disp {
	case "", exceptions.DispositionActive, exceptions.DispositionExpiredWaiver:
		return true
	case exceptions.DispositionBaselined, exceptions.DispositionWaived:
		return false
	default:
		return false
	}
}

func resolveSiteVerdict(run *conformance.Run, activeFindings int) string {
	if verdict := string(run.Summary.Verdict); verdict != "" {
		return verdict
	}

	switch {
	case activeFindings > 0:
		return "violation"
	case len(run.Rules) == 0:
		return "unknown"
	default:
		return "pass"
	}
}

func proofCardCounts(proofCard *prove.ProofCard) (proven, weak int) {
	if proofCard == nil {
		return 0, 0
	}

	return proofCard.Proven, proofCard.Weak
}

func computeCoveragePercent(run *conformance.Run) float64 {
	var total float64

	count := 0

	for i := range run.Rules {
		if cov := run.Rules[i].Coverage; cov != nil {
			total += cov.Files.Ratio
			count++
		}
	}

	if count == 0 {
		return 0
	}

	return (total / float64(count)) * percentMultiplier
}

func writePortalDataFiles(outputDir string, doc *portalBundle) error {
	dataDir := filepath.Join(outputDir, "data")
	files := []portalFile{
		{name: "results.json", value: doc.Run},
		{name: "stats.json", value: doc.Stats},
		{name: "witnesses.json", value: doc.Witnesses},
		{name: "portal.json", value: doc},
		{name: "proof-card.json", value: portalProofCardPayload(doc.ProofCard)},
	}

	for _, item := range files {
		raw, err := canonjson.Marshal(item.value)
		if err != nil {
			return fmt.Errorf("encode %s: %w", item.name, err)
		}

		if err := fsutil.WriteFileAtomic(filepath.Join(dataDir, item.name), append(raw, '\n')); err != nil {
			return fmt.Errorf("write %s: %w", item.name, err)
		}
	}

	return nil
}

func portalProofCardPayload(proofCard *prove.ProofCard) any {
	if proofCard != nil {
		return proofCard
	}

	return map[string]any{"rules": []any{}}
}

func writePortalIndex(outputDir string, doc *portalBundle) error {
	portalJSON, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("encode portal payload: %w", err)
	}

	indexHTML := renderPortalHTML(doc.Title, safeInlineJSON(portalJSON))
	if err := fsutil.WriteFileAtomic(filepath.Join(outputDir, "index.html"), []byte(indexHTML)); err != nil {
		return fmt.Errorf("write index.html: %w", err)
	}

	return nil
}

func safeInlineJSON(raw []byte) string {
	text := string(raw)
	text = strings.ReplaceAll(text, "</", "<\\/")
	text = strings.ReplaceAll(text, "\u2028", "\\u2028")
	text = strings.ReplaceAll(text, "\u2029", "\\u2029")

	return text
}

func renderPortalHTML(title, inlineJSON string) string {
	escapedTitle := html.EscapeString(title)

	return portalHTMLHeadPrefix + escapedTitle + portalHTMLHeaderPrefix + escapedTitle + portalHTMLBodyPrefix + inlineJSON + portalHTMLScriptTail
}
