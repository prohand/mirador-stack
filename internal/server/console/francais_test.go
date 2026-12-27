// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"html/template"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"

	"mirador-stack/internal/agent/distant"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/motifs"
	"mirador-stack/internal/server/stockage"
	essais "mirador-stack/internal/sondes"
)

// Versions françaises utiles aux tests seulement (SPEC § 453) : le serveur
// appelle toujours la version « L », avec la langue du lecteur.

func pucesSonde(s essais.Sonde, lues map[string]map[string]alertes.Echantillon, k string, t time.Time) (cible string, https bool, p []puceTache) {
	return pucesSondeL(i18n.FR, s, lues, k, t)
}

func regrouper(ls []stockage.Ligne, tri string, debut, fin int64, reg *motifs.Registre, t time.Time) []groupeLogs {
	return regrouperL(i18n.FR, ls, tri, debut, fin, reg, t)
}

func calculerHistogramme(ls []stockage.Ligne, debut, fin int64, loc *time.Location) histogramme {
	return calculerHistogrammeL(i18n.FR, ls, debut, fin, loc)
}

func barresFlux(b fluxbloques.Bilan) ([]barreFlux, [3]string, string) {
	return barresFluxL(i18n.FR, b)
}

func bullesFlux(pays []fluxbloques.Compte) []bulleFlux {
	return bullesFluxL(i18n.FR, pays)
}

func resumeGroupe(as []vueAlerte, vue string, sites map[string]string) string {
	return resumeGroupeL(i18n.FR, as, vue, sites)
}

func (c *Console) courbeAlerte(ctx context.Context, expr string, alerte labels.Labels, gravite string, t time.Time, duree time.Duration, largeur, hauteur float64) template.HTML {
	return c.courbeAlerteL(ctx, i18n.FR, expr, alerte, gravite, t, duree, largeur, hauteur)
}

func svgCourbe(ts []int64, vs []float64, debut, fin time.Time, seuil float64, aSeuil bool, gravite string, l, h float64) template.HTML {
	return svgCourbeL(i18n.FR, ts, vs, debut, fin, seuil, aSeuil, gravite, l, h)
}

func resultatServices(v *vueVerif, echecs []string) *resultatVerification {
	return resultatServicesL(i18n.FR, v, echecs)
}

func resultatAlerte(v *vueVerif, enCours bool, quoi string) *resultatVerification {
	return resultatAlerteL(i18n.FR, v, enCours, quoi)
}

func quantileSeaux(q float64, seaux map[float64]float64) float64 {
	v, _ := quantilePlusTW(q, seaux)
	return v
}

func prochaineTexte(p, maintenant time.Time) string {
	return prochaineTexteL(i18n.FR, p, maintenant)
}

func descriptionTache(source, nom string) string {
	return descriptionTacheL(i18n.FR, source, nom)
}

func appliquerModele(t *Tableau, p Panneau, id string, remplacer bool) (Panneau, error) {
	return appliquerModeleL(i18n.FR, t, p, id, remplacer)
}

func expliquer(e parser.Expr) string { return expliquerL(i18n.FR, e) }

func classerSurveillance(cfg *distant.ConfigDistante, ech []alertes.Echantillon, capable bool) vueSurveillance {
	return classerSurveillanceL(cfg, ech, capable, i18n.FR)
}

func (c *Console) avancementCertificat(ctx context.Context, nomCollecteur string, s vueSyslog, r reglagesCertificats, t time.Time) avancement {
	return c.avancementCertificatL(ctx, i18n.FR, nomCollecteur, s, r, t)
}

func lignesDomaines(ds []domaines.Domaine, t time.Time) []ligneDomaine {
	return lignesDomainesL(i18n.FR, ds, t)
}

func porteeLisible(p string, noms map[string]string) string {
	return porteeLisibleL(i18n.FR, p, noms)
}

func (c *Console) regarderAccueil(ctx context.Context, d *donneesAccueil, majEchec map[string]string, t time.Time) donneesRegarder {
	return c.regarderAccueilL(ctx, i18n.FR, d, majEchec, t)
}

func raisonsMachines(d *donneesAccueil, majEchec map[string]string) []raisonMachine {
	return raisonsMachinesL(i18n.FR, d, majEchec)
}

func textePanne(p flotte.Panne) string { return textePanneEv(p).texte(i18n.FR) }
