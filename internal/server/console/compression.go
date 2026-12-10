// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Compression des réponses de l'interface (SPEC § 182, revue de
// l'interface du 10/12, A3). Les fichiers statiques étaient déjà envoyés
// compressés (une fois pour toutes, au démarrage) ; les pages partaient
// telles quelles (/logs : ~250 Kio, /rules : ~160 Kio). Elles sont
// maintenant compressées à l'envoi, fragments rechargés compris :
//
//   - seulement si le navigateur l'accepte (Accept-Encoding: gzip) ;
//   - seulement du texte (HTML, JSON, texte, CSV, SVG…), jamais un flux
//     en direct (text/event-stream), un fichier à télécharger (sauvegarde,
//     MSI : déjà compressés ou binaires), une réponse partielle (206) ni
//     une réponse déjà compressée ;
//   - seulement au-delà de 1 Kio (en dessous, l'en-tête gzip coûte plus
//     qu'il ne gagne) ;
//   - une réponse qui demande l'envoi immédiat (Flush) avant le premier
//     Kio n'est pas compressée (flux).
//
// Niveau 5 (sur 9) : presque le gain du niveau 9 pour environ deux fois
// moins de calcul. Les compresseurs sont réutilisés (sync.Pool) : pas de
// nouvelle réservation de ~800 Kio de tables à chaque page. Mesures :
// voir BenchmarkCompressionPage (compression_test.go).

// niveauGzip : niveau de compression des pages (1 rapide … 9 serré).
const niveauGzip = 5

// seuilGzip : taille en dessous de laquelle rien n'est compressé.
const seuilGzip = 1024

var compresseurs = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(io.Discard, niveauGzip)
	return zw
}}

// accepteGzip : le navigateur accepte gzip (« gzip;q=0 » : non).
func accepteGzip(r *http.Request) bool {
	for _, partie := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		nom, params, _ := strings.Cut(strings.TrimSpace(partie), ";")
		if !strings.EqualFold(strings.TrimSpace(nom), "gzip") {
			continue
		}
		if q, ok := strings.CutPrefix(strings.ReplaceAll(params, " ", ""), "q="); ok {
			if v, err := strconv.ParseFloat(q, 64); err == nil && v == 0 {
				return false
			}
		}
		return true
	}
	return false
}

// typeCompressible : contenu texte qui gagne à être compressé. Les flux
// en direct (text/event-stream) en sont exclus.
func typeCompressible(ct string) bool {
	t, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	switch {
	case t == "text/event-stream":
		return false
	case strings.HasPrefix(t, "text/"):
		return true
	}
	switch t {
	case "application/json", "application/javascript", "application/xml", "image/svg+xml",
		"application/yaml", "application/x-yaml", "application/manifest+json":
		return true
	}
	return false
}

// reponseGzip : ResponseWriter qui compresse si la réponse s'y prête. Le
// choix est fait au premier Kio écrit (ou à la fin, ou au premier Flush).
type reponseGzip struct {
	http.ResponseWriter
	r       *http.Request
	accepte bool
	code    int    // code demandé par le gestionnaire (0 : pas encore)
	tampon  []byte // premiers octets, avant le choix
	choisi  bool   // choix fait (gz != nil : compressé)
	gz      *gzip.Writer
}

// avecCompression : enveloppe w ; appeler fin() quand le gestionnaire a
// fini (écrit ce qui reste et rend le compresseur).
func avecCompression(w http.ResponseWriter, r *http.Request) *reponseGzip {
	return &reponseGzip{ResponseWriter: w, r: r, accepte: accepteGzip(r)}
}

// Unwrap : http.ResponseController (délais d'écriture des flux).
func (g *reponseGzip) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *reponseGzip) WriteHeader(code int) {
	if code < 200 { // réponses d'information : transmises telles quelles
		g.ResponseWriter.WriteHeader(code)
		return
	}
	if g.code == 0 {
		g.code = code
	}
	if g.choisi {
		return
	}
	// Sans corps : rien à compresser, l'en-tête part tout de suite.
	if code == http.StatusNoContent || code == http.StatusNotModified || g.r.Method == http.MethodHead {
		g.choisir(false)
	}
}

// compressible : la réponse peut être compressée (sans regarder la taille).
func (g *reponseGzip) compressible() bool {
	h := g.Header()
	if g.r.Method == http.MethodHead || h.Get("Content-Encoding") != "" || h.Get("Content-Range") != "" {
		return false
	}
	// Réponse partielle (206) : le navigateur assemble des morceaux du
	// fichier d'origine, jamais compressés.
	if g.code == http.StatusPartialContent {
		return false
	}
	return typeCompressible(h.Get("Content-Type"))
}

// choisir : envoie l'en-tête, compressé ou non, puis le tampon.
func (g *reponseGzip) choisir(compresser bool) {
	if g.choisi {
		return
	}
	g.choisi = true
	h := g.Header()
	if h.Get("Content-Type") == "" && len(g.tampon) > 0 {
		h.Set("Content-Type", http.DetectContentType(g.tampon))
	}
	if typeCompressible(h.Get("Content-Type")) && h.Get("Content-Encoding") == "" {
		h.Add("Vary", "Accept-Encoding")
	}
	if compresser {
		h.Set("Content-Encoding", "gzip")
		h.Del("Content-Length")
		zw, _ := compresseurs.Get().(*gzip.Writer)
		zw.Reset(g.ResponseWriter)
		g.gz = zw
	}
	if g.code == 0 {
		g.code = http.StatusOK
	}
	g.ResponseWriter.WriteHeader(g.code)
	if len(g.tampon) > 0 {
		if g.gz != nil {
			_, _ = g.gz.Write(g.tampon)
		} else {
			_, _ = g.ResponseWriter.Write(g.tampon) // #nosec G705 -- octets déjà produits par le gestionnaire (gabarits échappés), seulement retenus ici
		}
	}
	g.tampon = nil
}

func (g *reponseGzip) Write(p []byte) (int, error) {
	if !g.choisi {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(p))
		}
		if !g.accepte || !g.compressible() {
			g.choisir(false)
		} else {
			if len(g.tampon)+len(p) < seuilGzip {
				// Encore moins de 1 Kio : gardé (copie de quelques octets).
				g.tampon = append(g.tampon, p...)
				return len(p), nil
			}
			// Assez grand : compressé ; p est écrit plus bas, sans copie
			// (une page entière arrive souvent en un seul Write).
			g.choisir(true)
		}
	}
	if g.gz != nil {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

// Flush : envoi immédiat demandé. Avant le choix : pas de compression
// (flux) ; compressé : ce qui est prêt part tout de suite.
func (g *reponseGzip) Flush() {
	if !g.choisi {
		g.choisir(false)
	}
	if g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// fin : le gestionnaire a fini. Petite réponse (moins de 1 Kio) : envoyée
// telle quelle ; compressée : fin du flux gzip, compresseur rendu.
func (g *reponseGzip) fin() {
	if !g.choisi {
		if g.code == 0 && len(g.tampon) == 0 {
			return // rien d'écrit : net/http enverra « 200 » vide
		}
		g.choisir(false)
	}
	if g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		compresseurs.Put(g.gz)
		g.gz = nil
	}
}
