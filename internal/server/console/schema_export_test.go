// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// xmlBienForme : le texte se lit d'un bout à l'autre comme du XML.
func xmlBienForme(t *testing.T, nom, s string) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(s))
	for {
		_, err := d.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("%s : XML mal formé : %v", nom, err)
		}
	}
}

// reBaliseXML, reAttributXML : balises ouvrantes et noms de leurs attributs.
var (
	reBaliseXML   = regexp.MustCompile(`<[A-Za-z][^>]*>`)
	reAttributXML = regexp.MustCompile(`\s([A-Za-z_:][-\w:.]*)="`)
)

// sansAttributEnDouble : aucune balise n'a deux fois le même attribut
// (le décodeur de Go ne le vérifie pas ; draw.io refuse le fichier).
func sansAttributEnDouble(t *testing.T, nom, s string) {
	t.Helper()
	for _, b := range reBaliseXML.FindAllString(s, -1) {
		vus := map[string]bool{}
		for _, m := range reAttributXML.FindAllStringSubmatch(b, -1) {
			if vus[m[1]] {
				t.Fatalf("%s : attribut %q en double dans %.200s", nom, m[1], b)
			}
			vus[m[1]] = true
		}
	}
}

// compterAudit : lignes d'audit « export_schema ».
func (b *banc) compterAudit(t *testing.T, objet string) int {
	t.Helper()
	n := 0
	q := `SELECT COUNT(*) FROM audit WHERE action = 'export_schema'`
	var args []any
	if objet != "" {
		q += ` AND objet = ?`
		args = append(args, objet)
	}
	if err := b.c.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// seriesExportTest : un hôte Proxmox de 14 VM (dont une au nom piégé) et
// une machine Docker dans la première.
func seriesExportTest() []serieTest {
	var series []serieTest
	for i := 0; i < 14; i++ {
		id := itoa(int64(100 + i))
		nom := "vm" + id
		switch i {
		case 0:
			nom = "docker-1"
		case 1:
			nom = `=cmd|"<b>&x</b>`
		}
		series = append(series,
			serieTest{[]string{"__name__", "mirador_pve_invite_info", "instance", "pve1", "id", id, "type", "qemu", "nom", nom, "noeud", "pve1"}, constante(1)},
			serieTest{[]string{"__name__", "mirador_pve_invite_en_marche", "instance", "pve1", "id", id, "type", "qemu"}, constante(1)})
	}
	series = append(series,
		serieTest{[]string{"__name__", "node_docker_container_running", "instance", "docker-1", "name", "traefik", "restart_policy", "always"}, constante(1)})
	return series
}

// Lot 4 (SPEC § 214.9) : les six exports de la vue Hébergement ; SVG comme
// à l'écran, les autres complets ; chaque export noté dans l'audit.
func TestSchemaExportHebergement(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.metriquesSimulees(t, seriesExportTest())
	b.machinesApprouvees(t, "pve1", "docker-1", "nas")

	// La page propose les exports, avec la vue et le site.
	_, page, _ := b.get(cl, "/network-map?vue=hebergement")
	for _, attendu := range []string{
		`data-sr-ecran`, `data-sr-zoom hidden`, `data-sr-plein hidden`, ">Exporter ▾<",
		"Vue et site affichés", "<b>Hébergement</b> · tous les sites",
		`href="/network-map/export?format=svg&amp;vue=hebergement"`, `data-sr-png`,
		`href="/network-map/export?format=drawio&amp;vue=hebergement"`, "GraphML", "Chaque export est noté dans l'Audit.",
		`class="carte sr-volet sr-vide"`,
	} {
		if !strings.Contains(page, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	if strings.Contains(page, "style=") {
		t.Error("style en ligne dans la page (CSP)")
	}

	// SVG : comme à l'écran (« + 5 autres »), autonome, sans lien.
	code, svg, h := b.get(cl, "/network-map/export?format=svg&vue=hebergement")
	if code != http.StatusOK || !strings.HasPrefix(h.Get("Content-Type"), "image/svg+xml") ||
		!strings.Contains(h.Get("Content-Disposition"), `attachment; filename="mirador-schema-hebergement-`) {
		t.Fatalf("export SVG : %d %q %q", code, h.Get("Content-Type"), h.Get("Content-Disposition"))
	}
	xmlBienForme(t, "SVG", svg)
	sansAttributEnDouble(t, "SVG", svg)
	for _, attendu := range []string{`xmlns="http://www.w3.org/2000/svg"`, "<style>", "--carte:", ".sr-noeud .nom", `<symbol id="i-machines"`,
		`xlink:href="#i-machines"`, "+ 5 autres", ">pve1<", "mirador · Schéma réseau · Hébergement · tous les sites"} {
		if !strings.Contains(html.UnescapeString(svg), attendu) {
			t.Errorf("SVG : %q absent", attendu)
		}
	}
	for _, interdit := range []string{"<a ", `href="/`, "<b>&x", ":hover", "<script"} {
		if strings.Contains(svg, interdit) {
			t.Errorf("SVG : %q présent", interdit)
		}
	}
	// SVG déplié (comme l'écran déplié) : toutes les VM.
	_, svg, _ = b.get(cl, "/network-map/export?format=svg&vue=hebergement&deplier=pve1")
	if strings.Contains(html.UnescapeString(svg), "+ 5 autres") || !strings.Contains(svg, ">vm113<") {
		t.Error("SVG déplié : toutes les VM attendues")
	}

	// JSON : complet (14 VM sans déplier), liens hôte → VM → conteneur.
	code, corps, h := b.get(cl, "/network-map/export?format=json&vue=hebergement")
	if code != http.StatusOK || !strings.HasPrefix(h.Get("Content-Type"), "application/json") {
		t.Fatalf("export JSON : %d %q", code, h.Get("Content-Type"))
	}
	var x exportJSON
	if err := json.Unmarshal([]byte(corps), &x); err != nil {
		t.Fatalf("JSON : %v", err)
	}
	genres := map[string]int{}
	for _, e := range x.Elements {
		genres[e.Genre]++
	}
	if x.Format != "mirador-schema" || x.Version != 1 || x.Vue != "hebergement" || genres["qemu"] != 14 || genres["hote"] != 1 ||
		genres["conteneur"] != 1 || genres["machine"] != 1 || len(x.Chiffres) == 0 {
		t.Errorf("JSON : %+v, genres %v", x.Format, genres)
	}
	lien := func(src, cible string) bool {
		for _, l := range x.Liens {
			if l.Source == src && l.Cible == cible {
				return true
			}
		}
		return false
	}
	if !lien("m:pve1", "g:pve1/100") || !lien("g:pve1/100", "c:docker-1/traefik") {
		t.Errorf("JSON : liens hôte → VM → conteneur absents : %+v", x.Liens)
	}

	// draw.io : XML, une boîte par élément, texte brut (html=0).
	code, drawio, _ := b.get(cl, "/network-map/export?format=drawio&vue=hebergement")
	if code != http.StatusOK {
		t.Fatalf("export draw.io : %d", code)
	}
	xmlBienForme(t, "draw.io", drawio)
	sansAttributEnDouble(t, "draw.io", drawio)
	if n := strings.Count(drawio, `vertex="1"`); n != len(x.Elements) {
		t.Errorf("draw.io : %d boîtes, %d attendues", n, len(x.Elements))
	}
	if n := strings.Count(drawio, `edge="1"`); n != len(x.Liens) {
		t.Errorf("draw.io : %d liens, %d attendus", n, len(x.Liens))
	}
	if strings.Contains(drawio, "html=1") || !strings.Contains(drawio, `label="=cmd|&#34;&lt;b&gt;&amp;x&lt;/b&gt;`) {
		t.Error("draw.io : texte des boîtes mal échappé")
	}

	// GraphML : XML, nœuds et arêtes.
	_, graphml, _ := b.get(cl, "/network-map/export?format=graphml&vue=hebergement")
	xmlBienForme(t, "GraphML", graphml)
	sansAttributEnDouble(t, "GraphML", graphml)
	if strings.Count(graphml, "<node ") != len(x.Elements) || strings.Count(graphml, "<edge ") != len(x.Liens) || !strings.Contains(graphml, "<y:ShapeNode>") {
		t.Error("GraphML : nœuds, arêtes ou boîtes yEd absents")
	}

	// CSV : BOM, « ; », une ligne par élément et par lien, aucune formule.
	_, csvTexte, h := b.get(cl, "/network-map/export?format=csv&vue=hebergement")
	if !strings.HasPrefix(h.Get("Content-Type"), "text/csv") || !strings.HasPrefix(csvTexte, "\ufeff") {
		t.Fatal("CSV : type ou BOM absent")
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(csvTexte, "\ufeff")))
	r.Comma = ';'
	lignes, err := r.ReadAll()
	if err != nil {
		t.Fatalf("CSV : %v", err)
	}
	if len(lignes) != 1+len(x.Elements)+len(x.Liens) || lignes[0][0] != "Type" {
		t.Errorf("CSV : %d lignes", len(lignes))
	}
	if !strings.Contains(csvTexte, `'=cmd|`) {
		t.Error("CSV : formule non neutralisée")
	}

	// PNG : le SVG, noté « png ».
	if code, _, _ := b.get(cl, "/network-map/export?format=svg&pour=png&vue=hebergement"); code != http.StatusOK {
		t.Errorf("SVG pour PNG : %d", code)
	}
	if n := b.compterAudit(t, ""); n != 7 {
		t.Errorf("audit : %d exports notés, 7 attendus", n)
	}
	if b.compterAudit(t, "png · hebergement") != 1 || b.compterAudit(t, "drawio · hebergement") != 1 {
		t.Error("audit : objet de l'export faux")
	}
	_, audit, _ := b.get(cl, "/audit")
	if !strings.Contains(html.UnescapeString(audit), "Schéma réseau exporté (png · hebergement)") {
		t.Error("audit : phrase de l'export absente")
	}

	// Format inconnu, préchargement : refusés, rien de noté.
	if code, _, _ := b.get(cl, "/network-map/export?format=pdf&vue=hebergement"); code != http.StatusBadRequest {
		t.Errorf("format inconnu : %d", code)
	}
	req, _ := http.NewRequest(http.MethodGet, b.srv.URL+"/network-map/export?format=csv&vue=hebergement", nil)
	req.Header.Set("Sec-Purpose", "prefetch")
	if resp, err := cl.Do(req); err != nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("préchargement : %v %v", err, resp)
	} else {
		resp.Body.Close()
	}
	if n := b.compterAudit(t, ""); n != 7 {
		t.Errorf("audit : %d après refus, 7 attendus", n)
	}
}

// Vues logique et physique : exports complets (toutes les adresses, tous
// les appareils, ports des liens) ; module désactivé : 404.
func TestSchemaExportLogiquePhysique(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "pve1", "vps1", "sw-coeur", "sw-bureau", "nas")
	b.ipamDonnees(t)
	b.activerIpamTest(t, cl)
	b.metriquesSimulees(t, seriesPhysiqueTest())

	_, corps, _ := b.get(cl, "/network-map/export?format=json&vue=logique")
	var x exportJSON
	if err := json.Unmarshal([]byte(corps), &x); err != nil {
		t.Fatalf("JSON logique : %v", err)
	}
	trouve := map[string]elementGraphe{}
	for _, e := range x.Elements {
		trouve[e.ID] = e
	}
	if trouve["internet"].Genre != "internet" || trouve["r:192.168.10.0/24"].Genre != "sous-reseau" || trouve["ip:192.168.10.60"].Etat != "conflit" {
		t.Errorf("JSON logique : éléments attendus absents : %v", x.Elements)
	}
	if e := trouve["ip:192.168.10.60"]; e.Parent != "r:192.168.10.0/24" || e.IP != "192.168.10.60" {
		t.Errorf("adresse : %+v", e)
	}

	_, corps, _ = b.get(cl, "/network-map/export?format=json&vue=physique")
	x = exportJSON{}
	if err := json.Unmarshal([]byte(corps), &x); err != nil {
		t.Fatalf("JSON physique : %v", err)
	}
	cables, wan, sansLien := 0, 0, false
	for _, l := range x.Liens {
		switch l.Genre {
		case "cable":
			if l.PortSource != "" || l.PortCible != "" {
				cables++
			}
		case "wan":
			wan++
		}
	}
	for _, e := range x.Elements {
		if e.ID == "m:vps1" && e.Detail == "branchement inconnu" {
			sansLien = true
		}
	}
	if cables == 0 || wan == 0 || !sansLien {
		t.Errorf("JSON physique : câbles avec ports %d, WAN %d, vps1 sans branchement %v", cables, wan, sansLien)
	}
	_, drawio, _ := b.get(cl, "/network-map/export?format=drawio&vue=physique")
	xmlBienForme(t, "draw.io physique", drawio)
	sansAttributEnDouble(t, "draw.io physique", drawio)
	if !strings.Contains(drawio, "shape=cloud") || !strings.Contains(drawio, " → ") {
		t.Error("draw.io physique : Internet ou ports des liens absents")
	}
	_, svg, _ := b.get(cl, "/network-map/export?format=svg&vue=logique")
	xmlBienForme(t, "SVG logique", svg)
	if !strings.Contains(svg, `<g class="sr-cadre">`) {
		t.Error("SVG logique : cadres sans lien attendus")
	}

	// Module désactivé : plus d'export.
	v := url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_docker": {"1"}}
	b.post(cl, "/settings/features", v)
	if code, _, _ := b.get(cl, "/network-map/export?format=json&vue=logique"); code != http.StatusNotFound {
		t.Errorf("module désactivé : %d", code)
	}
}

// Placement automatique : aucune boîte ne déborde sur une autre.
func TestPlacerGraphe(t *testing.T) {
	g := &grapheSchema{}
	ajout := func(id, parent string) { g.Elements = append(g.Elements, elementGraphe{ID: id, Parent: parent}) }
	ajout("internet", "")
	for _, s := range []string{"a", "b"} {
		ajout("site:"+s, "internet")
		for i := 0; i < 3; i++ {
			r := "r:" + s + itoa(int64(i))
			ajout(r, "site:"+s)
			for j := 0; j < 5; j++ {
				ajout("ip:"+r+itoa(int64(j)), r)
			}
		}
	}
	ajout("seule", "")
	ajout("orphelin", "absent") // parent inconnu : racine
	pos := placerGraphe(g, map[string]bool{"r:b1": true})
	if len(pos) != len(g.Elements) {
		t.Fatalf("%d places pour %d éléments", len(pos), len(g.Elements))
	}
	for i, a := range g.Elements {
		pa := pos[a.ID]
		for _, b := range g.Elements[i+1:] {
			pb := pos[b.ID]
			if pa.X < pb.X+pb.L && pb.X < pa.X+pa.L && pa.Y < pb.Y+pb.H && pb.Y < pa.Y+pa.H {
				t.Errorf("%s %+v et %s %+v se chevauchent", a.ID, pa, b.ID, pb)
			}
		}
	}
	if !pos["ip:r:a00"].Gauche || pos["r:a0"].Gauche || pos["r:b1"].H != hNoeudG+h3LignesG {
		t.Error("feuilles en colonne, 3e ligne attendues")
	}
	// Trajets : tout coude est fait de segments droits (horizontal ou
	// vertical), du départ sous le parent à l'arrivée sur la cible.
	for _, e := range g.Elements {
		b := pos[e.ID]
		if e.Parent == "" || e.Parent == "absent" {
			if len(b.Coudes) > 0 {
				t.Errorf("%s : racine avec un trajet", e.ID)
			}
			continue
		}
		p := pos[e.Parent]
		pts := [][2]float64{{b.SortieX, p.Y + p.H}}
		pts = append(pts, b.Coudes...)
		if b.Gauche {
			pts = append(pts, [2]float64{b.X, b.Y + b.H/2})
		} else {
			pts = append(pts, [2]float64{b.CX(), b.Y})
		}
		for i := 1; i < len(pts); i++ {
			if pts[i][0] != pts[i-1][0] && pts[i][1] != pts[i-1][1] {
				t.Errorf("%s : segment en biais %v → %v", e.ID, pts[i-1], pts[i])
			}
		}
		if b.SortieX < p.X || b.SortieX > p.X+p.L {
			t.Errorf("%s : départ hors du parent", e.ID)
		}
	}
	// Ressources du SVG : couleurs du thème clair, symboles.
	css, symboles := ressourcesSVG()
	if !strings.HasPrefix(css, "svg {--fond: #F7F7F8;") || symboles["reseau"] == "" || !bytes.Contains([]byte(css), []byte(".sr-puce.conflit rect")) {
		t.Errorf("ressources du SVG : %.80q, %d symboles", css, len(symboles))
	}
}
