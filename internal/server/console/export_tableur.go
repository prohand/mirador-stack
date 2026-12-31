// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"

	"mirador-stack/internal/i18n"
)

// Exports pour un tableur (SPEC § 573) : un seul format pour toutes les pages.
// Avant, quatre exports sur six s'ouvraient mal dans Excel en français (tout
// dans une colonne, accents abîmés).

// enTeteTableur : fichier CSV nommé, jamais gardé en cache ; la marque de
// début (BOM) fait lire les accents par le tableur.
func enTeteTableur(w http.ResponseWriter, nom string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+nom+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\ufeff"))
}

// csvTableur : le fichier commencé, avec sa ligne de titres traduite.
// Séparateur « ; », celui des tableurs en français. Finir par Flush.
func csvTableur(q *req, nom string, titres ...string) *csv.Writer {
	enTeteTableur(q.w, nom)
	w := csv.NewWriter(q.w)
	w.Comma = ';'
	ligne := make([]string, len(titres))
	for i, t := range titres {
		ligne[i] = q.T(t)
	}
	_ = w.Write(ligne)
	return w
}

// nombreTableur : virgule décimale en français (« 1.5 » y devient une date).
func nombreTableur(l i18n.Langue, v float64, decimales int) string {
	s := strconv.FormatFloat(v, 'f', decimales, 64)
	if l == i18n.EN {
		return s
	}
	return strings.Replace(s, ".", ",", 1)
}

// ouiNon : une réponse lisible au lieu de « true » et « false ».
func ouiNon(q *req, b bool) string {
	if b {
		return q.T("oui")
	}
	return q.T("non")
}
