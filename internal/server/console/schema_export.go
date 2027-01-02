// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Schéma réseau, lot 4 (maquette validée le 13/12, SPEC § 214.9) : exports.
//
//   - /network-map/export?format=svg : le dessin comme à l'écran (même vue,
//     même site, mêmes groupes repliés ou dépliés), en un fichier SVG
//     autonome (styles et symboles dedans, aucun lien) ;
//   - format=svg&pour=png : le même SVG, que le navigateur change en PNG
//     (canevas, aucun calcul d'image sur le serveur) ; noté « png » ;
//   - format=drawio, graphml, csv, json : le schéma complet, rien de replié
//     (schema_graphe.go), placé tout seul pour draw.io et yEd.
//
// Mêmes droits que la page (rôle lecture, refusée aux comptes limités à un
// site : c'est une carte de tout le réseau). Chaque export est noté dans
// l'audit ; si l'audit est indisponible, pas d'export (comme l'export de la
// configuration, SPEC § 181).

// exportSchema : une entrée du menu « Exporter ».
type exportSchema struct {
	Titre, Aide, Lien string
	PNG               bool // fait par le navigateur (caché sans JavaScript)
}

// formatsExport : formats acceptés → type MIME et extension.
var formatsExport = map[string]struct{ mime, ext string }{
	"svg":     {"image/svg+xml; charset=utf-8", "svg"},
	"drawio":  {"application/vnd.jgraph.mxfile; charset=utf-8", "drawio"},
	"graphml": {"application/graphml+xml; charset=utf-8", "graphml"},
	"csv":     {"text/csv; charset=utf-8", "csv"},
	"json":    {"application/json; charset=utf-8", "json"},
}

// nomsVues : nom affiché de chaque vue (onglets, exports).
var nomsVues = map[string]string{
	"logique":     "Logique (IP, VLAN)",
	"physique":    "Physique (câbles, ports)",
	"debits":      "Débits (direct)",
	"hebergement": "Hébergement",
}

// outilsSchema : barre d'outils de la page (nom de la vue, exports).
func (c *Console) outilsSchema(q *req, e etatSchema, d *donneesSchema) {
	d.NomVue = q.T(nomsVues[e.vue])
	d.NomSite = e.site
	if d.NomSite == "" {
		d.NomSite = q.T("tous les sites")
	}
	d.LienFermer = e.lien("", e.deplier)
	base := url.Values{}
	base.Set("vue", e.vue)
	if e.site != "" {
		base.Set("site", e.site)
	}
	lien := func(format string, deplier bool, pour string) string {
		v := maps.Clone(base)
		v.Set("format", format)
		if deplier && e.deplier != "" {
			v.Set("deplier", e.deplier)
		}
		if pour != "" {
			v.Set("pour", pour)
		}
		return "/network-map/export?" + v.Encode()
	}
	d.Exports = []exportSchema{
		{Titre: q.T("Image SVG"), Aide: q.T("nette à toute taille, pour un document"), Lien: lien("svg", true, "")},
		{Titre: q.T("Image PNG"), Aide: q.T("pour un message ou un ticket"), Lien: lien("svg", true, "png"), PNG: true},
		{Titre: "draw.io", Aide: q.T("à retoucher dans diagrams.net (boîtes et liens modifiables)"), Lien: lien("drawio", false, "")},
		{Titre: "GraphML", Aide: q.T("pour yEd, Gephi"), Lien: lien("graphml", false, "")},
		{Titre: "CSV", Aide: q.T("éléments et liens, pour un tableur"), Lien: lien("csv", false, "")},
		{Titre: "JSON", Aide: q.T("tout le détail, pour un script"), Lien: lien("json", false, "")},
	}
}

// reNomFichier : caractères gardés dans un nom de fichier.
var reNomFichier = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// exportSchemaPage : GET /network-map/export.
func (c *Console) exportSchemaPage(q *req) {
	if !c.schemaActif() {
		c.fonctionAbsente(q, "schema")
		return
	}
	// Préchargement du navigateur (survol d'un lien) : refusé, sinon une
	// ligne d'audit sans export voulu.
	if estPrecharge(q.r) {
		http.Error(q.w, "", http.StatusServiceUnavailable)
		return
	}
	u := q.r.URL.Query()
	format := u.Get("format")
	f, ok := formatsExport[format]
	if !ok {
		http.Error(q.w, q.T("format inconnu"), http.StatusBadRequest)
		return
	}
	png := format == "svg" && u.Get("pour") == "png"
	mode := "graphe"
	if format == "svg" {
		mode = "dessin"
	}
	d, e, ok := c.calculerSchema(q, mode)
	if !ok {
		return
	}
	d.NomVue, d.NomSite = q.T(nomsVues[e.vue]), e.site
	if d.NomSite == "" {
		d.NomSite = q.T("tous les sites")
	}
	// Contenu d'abord (une erreur n'est pas notée comme un export fait).
	var b bytes.Buffer
	var err error
	switch format {
	case "svg":
		if d.Dessin == nil {
			msg := d.Message
			if msg == "" {
				msg = q.T("Rien à exporter pour ce choix.")
			}
			http.Error(q.w, msg, http.StatusNotFound)
			return
		}
		err = c.ecrireSVG(&b, q, &d)
	default:
		g := d.graphe
		if g == nil {
			g = &grapheSchema{}
		}
		switch format {
		case "drawio":
			err = ecrireDrawio(&b, q, &d, g)
		case "graphml":
			err = ecrireGraphML(&b, q, &d, g)
		case "csv":
			err = ecrireCSV(&b, q, g)
		case "json":
			err = ecrireJSON(&b, q, e, &d, g)
		}
	}
	if err != nil {
		c.journal.Error("schéma réseau : export", "format", format, "erreur", err)
		http.Error(q.w, q.T("Erreur interne."), http.StatusInternalServerError)
		return
	}
	objet := format
	if png {
		objet = "png"
	}
	objet += " · " + e.vue
	if e.site != "" {
		objet += " · " + e.site
	}
	if err := Auditer(q.r.Context(), c.db, q.qui(), "export_schema", objet, "", "", q.ip.String(), q.t); err != nil {
		http.Error(q.w, q.T("journal d'audit indisponible : export refusé"), http.StatusInternalServerError)
		return
	}
	nom := "mirador-schema-" + e.vue
	if s := strings.Trim(reNomFichier.ReplaceAllString(e.site, "-"), "-"); s != "" {
		nom += "-" + s
	}
	nom += "-" + q.t.In(fuseau.Load()).Format("20060102-1504") + "." + f.ext
	h := q.w.Header()
	h.Set("Content-Type", f.mime)
	h.Set("Content-Disposition", `attachment; filename="`+nom+`"`)
	h.Set("Content-Length", strconv.Itoa(b.Len()))
	_, _ = q.w.Write(b.Bytes())
}

// piedSchema : « mirador · Schéma réseau · Logique (IP, VLAN) · tous les
// sites · 13/12/2026 15:04 ».
func piedSchema(q *req, d *donneesSchema) string {
	return strings.Join([]string{"Mirador", q.T("Schéma réseau"), d.NomVue, d.NomSite, q.t.In(fuseau.Load()).Format("02/01/2006 15:04")}, " · ")
}

// --- SVG ---------------------------------------------------------------------------------

// ressourcesSVG : styles et symboles du dessin, tirés une fois de la
// feuille de style et des morceaux embarqués (~10 Kio gardés).
var ressourcesSVG = sync.OnceValues(func() (string, map[string]string) {
	css, _ := fichiers.ReadFile("statique/mirador.css")
	var b strings.Builder
	// Couleurs du thème clair (premier bloc :root), sur la racine du SVG.
	lignes := strings.Split(string(css), "\n")
	dedans := false
	for _, l := range lignes {
		t := strings.TrimSpace(l)
		switch {
		case !dedans && t == ":root {":
			dedans = true
			b.WriteString("svg {")
		case dedans && t == "}":
			b.WriteString("}\n")
			dedans = false
		case dedans && strings.HasPrefix(t, "--"):
			b.WriteString(t)
		}
		if b.Len() > 0 && !dedans {
			break
		}
	}
	// Règles du dessin (une par ligne dans la feuille), sans survol.
	prefixes := []string{".sr-lien", ".sr-texte", ".sr-nuage", ".sr-zone", ".sr-groupe", ".sr-noeud", ".sr-point", ".sr-cadre", ".sr-puce", ".sr-panneau"}
	for _, l := range lignes {
		for _, p := range prefixes {
			if strings.HasPrefix(l, p) && !strings.Contains(l, ":hover") && !strings.Contains(l, ":focus") {
				b.WriteString(l + "\n")
				break
			}
		}
	}
	b.WriteString(`text { font-family: "Inter", system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; }` + "\n")
	b.WriteString(".sr-fond { fill: var(--carte); }\n.sr-pied { fill: var(--pale); font-size: 11px; }\n")
	morceaux, _ := fichiers.ReadFile("gabarits/morceaux.html")
	symboles := map[string]string{}
	for _, m := range reSymbole.FindAllStringSubmatch(string(morceaux), -1) {
		symboles[m[1]] = m[0]
	}
	return b.String(), symboles
})

var reSymbole = regexp.MustCompile(`<symbol id="i-([a-z0-9-]+)"[^>]*>.*?</symbol>`)

// ecrireSVG : le dessin de la page en un fichier SVG autonome.
func (c *Console) ecrireSVG(w *bytes.Buffer, q *req, d *donneesSchema) error {
	ds := *d.Dessin
	// Pas de lien dans un fichier : ils mèneraient à l'interface.
	ds.Cadres = slices.Clone(ds.Cadres)
	for i := range ds.Cadres {
		ds.Cadres[i].Lien = ""
	}
	ds.Noeuds = slices.Clone(ds.Noeuds)
	for i := range ds.Noeuds {
		ds.Noeuds[i].Lien = ""
	}
	ds.Puces = slices.Clone(ds.Puces)
	for i := range ds.Puces {
		ds.Puces[i].Lien = ""
	}
	if ds.Panneau != nil {
		p := *ds.Panneau
		p.Lignes = slices.Clone(p.Lignes)
		for i := range p.Lignes {
			p.Lignes[i].Lien = ""
		}
		ds.Panneau = &p
	}
	t, err := c.gab(q.l).page("schema")
	if err != nil {
		return err
	}
	var corps bytes.Buffer
	if err := t.ExecuteTemplate(&corps, "schema-svg", &ds); err != nil {
		return err
	}
	css, symboles := ressourcesSVG()
	var utiles []string
	for _, n := range ds.Noeuds {
		if s, ok := symboles[n.Icone]; ok && !slices.Contains(utiles, s) {
			utiles = append(utiles, s)
		}
	}
	h := ds.H + 30 // pied
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>`+"\n"+
		`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="%.0f" height="%.0f" viewBox="0 0 %.0f %.0f">`+"\n",
		ds.L, h, ds.L, h)
	w.WriteString("<title>")
	_ = xml.EscapeText(w, []byte(ds.Aide))
	w.WriteString("</title>\n<style>\n" + css + "</style>\n<defs>" + strings.Join(utiles, "") + "</defs>\n")
	fmt.Fprintf(w, `<rect class="sr-fond" width="%.0f" height="%.0f"/>`+"\n", ds.L, h)
	// Symboles : xlink:href, lu aussi par les logiciels plus anciens
	// (Inkscape 0.92, LibreOffice).
	w.WriteString(strings.ReplaceAll(corps.String(), ` href="#i-`, ` xlink:href="#i-`))
	fmt.Fprintf(w, `<text class="sr-pied" x="20" y="%.0f">`, ds.H+18)
	_ = xml.EscapeText(w, []byte(piedSchema(q, d)))
	w.WriteString("</text>\n</svg>\n")
	return nil
}

// --- Textes communs aux exports complets ----------------------------------------------------

// liensGraphe : libellé de chaque genre de lien.
var liensGraphe = map[string]string{
	"contient": "contient",
	"cable":    "câble",
	"wifi":     "Wi-Fi",
	"wan":      "WAN",
	"heberge":  "héberge",
}

// etiquetteLien : « p12 → p3 · 1 G · déduit » (ports, vitesse, débits).
func (q *req) etiquetteLien(l lienGraphe) string {
	var m []string
	ports := portCourt(l.PortSource)
	if l.PortCible != "" {
		ports = strings.TrimSpace(ports + " → " + portCourt(l.PortCible))
	}
	if ports != "" {
		m = append(m, ports)
	}
	if v := q.vitesseCourte(l.VitesseMbps); v != "" {
		m = append(m, v)
	}
	if l.Genre == "wifi" {
		m = append(m, "Wi-Fi")
	}
	if l.Deduit {
		m = append(m, q.T("déduit"))
	}
	if l.Lent {
		m = append(m, q.T("plus lent que d'habitude"))
	}
	if l.DebitBas != nil && l.DebitHaut != nil {
		m = append(m, q.fleches(*l.DebitBas, *l.DebitHaut))
	}
	if l.Occupation != nil {
		m = append(m, pctOcc(*l.Occupation))
	}
	return strings.Join(m, " · ")
}

// infosTexte : « clé=valeur ; … », clés triées.
func infosTexte(m map[string]string) string {
	cles := slices.Sorted(maps.Keys(m))
	out := make([]string, len(cles))
	for i, k := range cles {
		out[i] = k + "=" + m[k]
	}
	return strings.Join(out, " ; ")
}

// --- draw.io (diagrams.net) ---------------------------------------------------------------

// attrXML : valeur d'attribut XML échappée (guillemets, retours à la ligne).
func attrXML(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// styleDrawio : style d'une boîte selon son genre et son état (couleurs du
// thème clair de l'interface). Texte brut (html=0) : un nom n'est jamais
// lu comme du HTML par draw.io.
func styleDrawio(e elementGraphe) string {
	s := "rounded=1;html=0;whiteSpace=wrap;align=left;spacingLeft=10;fontSize=12;fontColor=#18181B;fillColor=#FFFFFF;strokeColor=#D4D4DA;arcSize=12;"
	switch e.Genre {
	case "internet":
		s = "shape=cloud;html=0;whiteSpace=wrap;fontSize=12;fontStyle=1;fontColor=#4A4A52;fillColor=#F3F3F5;strokeColor=#D4D4DA;"
	case "site", "sous-reseau", "adresses-publiques", "hote", "routeur", "switch", "borne":
		s += "fontStyle=1;fillColor=#F7F7F8;"
	case "switch-non-gere":
		s += "dashed=1;fillColor=#F7F7F8;"
	}
	switch e.Etat {
	case "alerte", "conflit":
		s += "strokeColor=#B42318;strokeWidth=2;"
		if e.Etat == "conflit" {
			s += "fillColor=#FDEDEC;"
		}
	case "avertissement":
		s += "strokeColor=#E5A000;strokeWidth=2;"
	case "inconnu":
		s += "fillColor=#FFF4E5;strokeColor=#E5A000;"
	case "arrete":
		s += "dashed=1;fontColor=#6B6B74;"
	}
	if e.Couleur != "" && e.Etat != "alerte" && e.Etat != "conflit" { // VLAN du sous-réseau
		s += "strokeColor=" + e.Couleur + ";strokeWidth=2;"
	}
	return s
}

// styleLienDrawio : style d'un lien (pointillés : déduit, Wi-Fi ; orange :
// lent) ; départ sous le parent, arrivée à gauche (colonne) ou en haut.
func styleLienDrawio(l lienGraphe, src, cib boiteGraphe) string {
	s := "edgeStyle=orthogonalEdgeStyle;rounded=0;html=0;endArrow=none;strokeColor=#6B6B74;strokeWidth=1.5;"
	if src.L > 0 {
		s += fmt.Sprintf("exitX=%.3f;exitY=1;exitDx=0;exitDy=0;", (cib.SortieX-src.X)/src.L)
	}
	if cib.Gauche {
		s += "entryX=0;entryY=0.5;entryDx=0;entryDy=0;"
	} else {
		s += "entryX=0.5;entryY=0;entryDx=0;entryDy=0;"
	}
	switch {
	case l.Genre == "wifi":
		s += "dashed=1;dashPattern=1 4;"
	case l.Deduit:
		s += "dashed=1;"
	}
	// Couleur du VLAN ou du trunk, épaisseur selon la vitesse (SPEC § 255.9).
	if l.Couleur != "" {
		s += "strokeColor=" + l.Couleur + ";"
	}
	if l.VitesseMbps > 0 {
		s += "strokeWidth=" + strconv.FormatFloat(epaisseurExport(l.VitesseMbps), 'f', -1, 64) + ";"
	}
	if l.Lent {
		s += "strokeColor=#E5A000;strokeWidth=3;"
	}
	return s
}

// textesBoites : texte de chaque boîte (nom, détail, et en 3e ligne le
// port et la vitesse du lien vers le parent : écrits dans la boîte, ils ne
// se chevauchent jamais) et boîtes à trois lignes.
func textesBoites(q *req, g *grapheSchema) (map[string]string, map[string]bool) {
	etiq := map[string]string{}
	for _, l := range g.Liens {
		if t := q.etiquetteLien(l); t != "" {
			etiq[l.Cible] = t
		}
	}
	textes := make(map[string]string, len(g.Elements))
	trois := map[string]bool{}
	for _, e := range g.Elements {
		t := e.Nom
		if e.Detail != "" && e.Detail != e.Nom {
			t += "\n" + e.Detail
		}
		if x := etiq[e.ID]; x != "" {
			t += "\n" + x
			trois[e.ID] = true
		}
		textes[e.ID] = t
	}
	return textes, trois
}

// ecrireDrawio : fichier .drawio (mxGraph), boîtes et liens modifiables.
func ecrireDrawio(w *bytes.Buffer, q *req, d *donneesSchema, g *grapheSchema) error {
	textes, trois := textesBoites(q, g)
	pos := placerGraphe(g, trois)
	ids := make(map[string]string, len(g.Elements)) // identifiant → n1, n2… (sûr dans le fichier)
	for i, e := range g.Elements {
		ids[e.ID] = "n" + strconv.Itoa(i+1)
	}
	w.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	w.WriteString(`<mxfile host="mirador" type="device">` + "\n")
	fmt.Fprintf(w, `<diagram id="mirador-schema" name="%s">`+"\n", attrXML(d.NomVue+" · "+d.NomSite))
	w.WriteString(`<mxGraphModel grid="1" gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="0" pageScale="1" math="0" shadow="0">` + "\n<root>\n")
	w.WriteString(`<mxCell id="0"/>` + "\n" + `<mxCell id="1" parent="0"/>` + "\n")
	for _, e := range g.Elements {
		p := pos[e.ID]
		fmt.Fprintf(w, `<UserObject id="%s" label="%s" mirador_id="%s" genre="%s"`, ids[e.ID], attrXML(textes[e.ID]), attrXML(e.ID), attrXML(e.Genre))
		for _, kv := range [][2]string{{"etat", e.Etat}, {"site", e.Site}, {"ip", e.IP}, {"mac", e.MAC}, {"machine", e.Machine}} {
			if kv[1] != "" {
				fmt.Fprintf(w, ` %s="%s"`, kv[0], attrXML(kv[1]))
			}
		}
		for _, k := range slices.Sorted(maps.Keys(e.Infos)) {
			if reCleInfo.MatchString(k) && !attributsDrawio[k] {
				fmt.Fprintf(w, ` %s="%s"`, k, attrXML(e.Infos[k]))
			}
		}
		fmt.Fprintf(w, `><mxCell style="%s" vertex="1" parent="1"><mxGeometry x="%.0f" y="%.0f" width="%.0f" height="%.0f" as="geometry"/></mxCell></UserObject>`+"\n",
			attrXML(styleDrawio(e)), p.X, p.Y, p.L, p.H)
	}
	for i, l := range g.Liens {
		s, c := ids[l.Source], ids[l.Cible]
		if s == "" || c == "" {
			continue
		}
		// Le détail du lien en données (Modifier les données) ; son texte
		// est dans la boîte de la cible.
		fmt.Fprintf(w, `<UserObject id="e%d" label="" genre="%s"`, i+1, attrXML(l.Genre))
		for _, kv := range [][2]string{{"port_source", l.PortSource}, {"port_cible", l.PortCible}, {"vitesse_mbps", nombreGraphe(l.VitesseMbps)}, {"origine", l.Origine}} {
			if kv[1] != "" {
				fmt.Fprintf(w, ` %s="%s"`, kv[0], attrXML(kv[1]))
			}
		}
		if l.Deduit {
			w.WriteString(` deduit="oui"`)
		}
		if l.Lent {
			w.WriteString(` lent="oui"`)
		}
		cib := pos[l.Cible]
		fmt.Fprintf(w, `><mxCell style="%s" edge="1" parent="1" source="%s" target="%s"><mxGeometry relative="1" as="geometry">`,
			attrXML(styleLienDrawio(l, pos[l.Source], cib)), s, c)
		if len(cib.Coudes) > 0 {
			w.WriteString(`<Array as="points">`)
			for _, pt := range cib.Coudes {
				fmt.Fprintf(w, `<mxPoint x="%.0f" y="%.0f"/>`, pt[0], pt[1])
			}
			w.WriteString(`</Array>`)
		}
		w.WriteString("</mxGeometry></mxCell></UserObject>\n")
	}
	w.WriteString("</root>\n</mxGraphModel>\n</diagram>\n</mxfile>\n")
	return nil
}

// reCleInfo : clés d'informations écrites comme attributs XML.
var reCleInfo = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// attributsDrawio : attributs déjà écrits ou lus par draw.io : une
// information du même nom n'est pas écrite (attribut en double = fichier
// refusé).
var attributsDrawio = map[string]bool{"id": true, "label": true, "mirador_id": true, "genre": true, "etat": true, "site": true,
	"ip": true, "mac": true, "machine": true, "placeholders": true, "tooltip": true, "link": true}

// --- GraphML (yEd, Gephi) -------------------------------------------------------------------

// ecrireGraphML : GraphML standard (données lues par Gephi et yEd) avec la
// place et le texte de chaque boîte pour yEd (extension yWorks).
func ecrireGraphML(w *bytes.Buffer, q *req, d *donneesSchema, g *grapheSchema) error {
	textes, trois := textesBoites(q, g)
	pos := placerGraphe(g, trois)
	w.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	w.WriteString(`<graphml xmlns="http://graphml.graphdrawing.org/xmlns" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:y="http://www.yworks.com/xml/graphml" ` +
		`xsi:schemaLocation="http://graphml.graphdrawing.org/xmlns http://www.yworks.com/xml/schema/graphml/1.1/ygraphml.xsd">` + "\n")
	cles := []struct{ id, pour, nom, genre string }{
		{"label", "node", "label", "string"}, {"genre", "node", "genre", "string"}, {"detail", "node", "detail", "string"},
		{"etat", "node", "etat", "string"}, {"site", "node", "site", "string"}, {"ip", "node", "ip", "string"},
		{"mac", "node", "mac", "string"}, {"machine", "node", "machine", "string"}, {"infos", "node", "infos", "string"},
		{"elabel", "edge", "label", "string"}, {"egenre", "edge", "genre", "string"}, {"psource", "edge", "port_source", "string"},
		{"pcible", "edge", "port_cible", "string"}, {"vitesse", "edge", "vitesse_mbps", "double"}, {"origine", "edge", "origine", "string"},
		{"deduit", "edge", "deduit", "boolean"}, {"lent", "edge", "lent", "boolean"},
		{"vlan", "edge", "vlan", "int"}, {"trunk", "edge", "trunk", "boolean"},
	}
	for _, k := range cles {
		fmt.Fprintf(w, `<key id="%s" for="%s" attr.name="%s" attr.type="%s"/>`+"\n", k.id, k.pour, k.nom, k.genre)
	}
	w.WriteString(`<key id="ng" for="node" yfiles.type="nodegraphics"/>` + "\n" + `<key id="eg" for="edge" yfiles.type="edgegraphics"/>` + "\n")
	fmt.Fprintf(w, `<graph id="%s" edgedefault="undirected">`+"\n", attrXML(d.NomVue+" · "+d.NomSite))
	donnee := func(cle, v string) {
		if v != "" {
			fmt.Fprintf(w, `<data key="%s">%s</data>`, cle, attrXML(v))
		}
	}
	for _, e := range g.Elements {
		p := pos[e.ID]
		fmt.Fprintf(w, `<node id="%s">`, attrXML(e.ID))
		donnee("label", e.Nom)
		donnee("genre", e.Genre)
		donnee("detail", e.Detail)
		donnee("etat", e.Etat)
		donnee("site", e.Site)
		donnee("ip", e.IP)
		donnee("mac", e.MAC)
		donnee("machine", e.Machine)
		donnee("infos", infosTexte(e.Infos))
		texte := textes[e.ID]
		bord, epais := "#D4D4DA", "1.0"
		switch e.Etat {
		case "alerte", "conflit":
			bord, epais = "#B42318", "2.0"
		case "avertissement", "inconnu":
			bord, epais = "#E5A000", "2.0"
		default:
			if e.Couleur != "" { // VLAN du sous-réseau (SPEC § 255.9)
				bord, epais = e.Couleur, "2.0"
			}
		}
		fmt.Fprintf(w, `<data key="ng"><y:ShapeNode><y:Geometry x="%.0f" y="%.0f" width="%.0f" height="%.0f"/><y:Fill color="#FFFFFF" transparent="false"/>`+
			`<y:BorderStyle color="%s" type="line" width="%s"/><y:NodeLabel alignment="left" fontSize="12" modelName="internal" modelPosition="l">%s</y:NodeLabel>`+
			`<y:Shape type="roundrectangle"/></y:ShapeNode></data></node>`+"\n", p.X, p.Y, p.L, p.H, bord, epais, attrXML(texte))
	}
	for i, l := range g.Liens {
		fmt.Fprintf(w, `<edge id="e%d" source="%s" target="%s">`, i+1, attrXML(l.Source), attrXML(l.Cible))
		donnee("elabel", q.etiquetteLien(l))
		donnee("egenre", l.Genre)
		donnee("psource", l.PortSource)
		donnee("pcible", l.PortCible)
		if l.VitesseMbps > 0 {
			donnee("vitesse", strconv.FormatFloat(l.VitesseMbps, 'f', -1, 64))
		}
		donnee("origine", l.Origine)
		if l.Deduit {
			donnee("deduit", "true")
		}
		if l.Lent {
			donnee("lent", "true")
		}
		if l.VLAN > 0 {
			donnee("vlan", strconv.Itoa(l.VLAN))
		}
		if l.Trunk {
			donnee("trunk", "true")
		}
		style := "line"
		if l.Deduit || l.Genre == "wifi" {
			style = "dashed"
		}
		// Trajet pour yEd : départs et arrivées comptés depuis le milieu
		// des boîtes, puis les coudes.
		src, cib := pos[l.Source], pos[l.Cible]
		tx, ty := 0.0, -cib.H/2
		if cib.Gauche {
			tx, ty = -cib.L/2, 0
		}
		fmt.Fprintf(w, `<data key="eg"><y:PolyLineEdge><y:Path sx="%.0f" sy="%.0f" tx="%.0f" ty="%.0f">`, cib.SortieX-src.CX(), src.H/2, tx, ty)
		for _, pt := range cib.Coudes {
			fmt.Fprintf(w, `<y:Point x="%.0f" y="%.0f"/>`, pt[0], pt[1])
		}
		couleur, largeur := "#6B6B74", 1.5
		if l.Couleur != "" {
			couleur = l.Couleur
		}
		if l.VitesseMbps > 0 {
			largeur = epaisseurExport(l.VitesseMbps)
		}
		if l.Lent {
			couleur, largeur = "#E5A000", 3
		}
		fmt.Fprintf(w, `</y:Path><y:LineStyle color="%s" type="%s" width="%.1f"/><y:Arrows source="none" target="none"/></y:PolyLineEdge></data></edge>`+"\n", couleur, style, largeur)
	}
	w.WriteString("</graph>\n</graphml>\n")
	return nil
}

// --- CSV ---------------------------------------------------------------------------------

// ecrireCSV : une ligne par élément puis une par lien (tableur français :
// « ; », BOM pour les accents, aucune formule exécutée).
func ecrireCSV(w *bytes.Buffer, q *req, g *grapheSchema) error {
	w.WriteString("\ufeff") // BOM : accents lus par le tableur
	cw := csv.NewWriter(w)
	cw.Comma = ';'
	ecrire := func(cases ...string) {
		for i := range cases {
			cases[i] = csvSur(cases[i])
		}
		_ = cw.Write(cases) // erreur rendue par cw.Error
	}
	ecrire(q.T("Type"), q.T("Identifiant"), q.T("Genre"), q.T("Nom"), q.T("Détail"), q.T("État"), q.T("Site"),
		q.T("Adresse IP"), q.T("Adresse MAC"), q.T("Machine"), q.T("Parent ou source"), q.T("Cible"), q.T("Port source"),
		q.T("Port cible"), q.T("Vitesse (Mbit/s)"), q.T("Origine"), q.T("Remarques"), q.T("Informations"))
	etat := func(s string) string {
		if l, ok := etatsGraphe[s]; ok {
			return q.T(l)
		}
		return s
	}
	for _, e := range g.Elements {
		ecrire(q.T("élément"), e.ID, q.libelleGenre(e.Genre), e.Nom, e.Detail, etat(e.Etat), e.Site,
			e.IP, e.MAC, e.Machine, e.Parent, "", "", "", "", "", "", infosTexte(e.Infos))
	}
	for _, l := range g.Liens {
		v := ""
		if l.VitesseMbps > 0 {
			v = strconv.FormatFloat(l.VitesseMbps, 'f', -1, 64)
		}
		var rem []string
		if l.Deduit {
			rem = append(rem, q.T("déduit"))
		}
		if l.Lent {
			rem = append(rem, q.T("plus lent que d'habitude"))
		}
		if l.Trunk {
			rem = append(rem, q.T("trunk"))
		} else if l.VLAN > 0 {
			rem = append(rem, "VLAN "+strconv.Itoa(l.VLAN))
		}
		if l.DebitBas != nil && l.DebitHaut != nil {
			rem = append(rem, q.fleches(*l.DebitBas, *l.DebitHaut))
		}
		if l.Occupation != nil {
			rem = append(rem, pctOcc(*l.Occupation))
		}
		genre := l.Genre
		if t, ok := liensGraphe[l.Genre]; ok {
			genre = q.T(t)
		}
		ecrire(q.T("lien"), "", genre, "", "", "", "", "", "", "", l.Source, l.Cible, l.PortSource,
			l.PortCible, v, l.Origine, strings.Join(rem, " · "), "")
	}
	cw.Flush()
	return cw.Error()
}

// --- JSON --------------------------------------------------------------------------------

// exportJSON : tout le détail, pour un script. Format décrit dans l'aide
// (docs/aide.md#schema-export) ; « version » change si un champ change de
// sens (des champs peuvent s'ajouter sans changer la version).
type exportJSON struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Vue      string          `json:"vue"`
	Site     string          `json:"site,omitempty"`
	GenereLe string          `json:"genere_le"`
	Chiffres []chiffreJSON   `json:"chiffres,omitempty"`
	Elements []elementGraphe `json:"elements"`
	Liens    []lienGraphe    `json:"liens"`
}

type chiffreJSON struct {
	Titre  string `json:"titre"`
	Valeur string `json:"valeur"`
	Detail string `json:"detail,omitempty"`
}

func ecrireJSON(w io.Writer, q *req, e etatSchema, d *donneesSchema, g *grapheSchema) error {
	x := exportJSON{Format: "mirador-schema", Version: 1, Vue: e.vue, Site: e.site, GenereLe: dateRFC(q.t),
		Elements: g.Elements, Liens: g.Liens}
	if x.Elements == nil {
		x.Elements = []elementGraphe{}
	}
	if x.Liens == nil {
		x.Liens = []lienGraphe{}
	}
	for _, ch := range d.Chiffres {
		x.Chiffres = append(x.Chiffres, chiffreJSON{Titre: ch.Titre, Valeur: ch.Valeur, Detail: ch.Bas})
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(x)
}
