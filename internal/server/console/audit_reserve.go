// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Journal d'audit lu par un compte « lecture » (revue du 25/12). Les pages
// Messagerie, Cybersécurité, Sécurité et Connexion unique sont réservées
// aux administrateurs, mais leurs actions écrivent dans l'audit des boîtes,
// des adresses IP et des comptes que tout le monde pouvait y relire. Pour un
// compte « lecture », ces valeurs sont remplacées par « ••• » ; l'action,
// l'heure, l'auteur et les réglages changés restent. Rien n'est retiré de la
// base, et l'administrateur voit tout.

// masqueAudit : mis à la place d'une valeur réservée (se lit pareil dans
// toutes les langues).
const masqueAudit = "•••"

// auditReserve : débuts de codes d'action des pages réservées, et ce qui est
// masqué de leurs lignes.
var auditReserve = []struct {
	debut   string
	masquer func(*ligneAudit)
}{
	{"mail_", masquerMail},                     // boîtes, adresses IP, comptes de messagerie
	{"pangolin_", masquerObjet},                // adresse et organisation d'un serveur Pangolin
	{"crowdsec_", masquerObjet},                // adresses bannies, adresse et compte de l'API
	{"rapports_", masquerObjet},                // boîte qui reçoit les rapports DMARC
	{"cyber_", masquerCible},                   // clé d'un constat : « sudo|machine|compte », « net|adresse|port »
	{"cle_ssh_nom", masquerObjet},              // clé SSH et nom donné (personne, appareil)
	{"ports_internet", masquerAdresses},        // adresses testées depuis Internet
	{"domaines_mail", masquerAdresses},         // domaines vérifiés
	{"ssh_adresse", masquerAdresses},           // adresses SSH connues
	{"reglages_securite", masquerAdresses},     // adresses autorisées
	{"annuler_non_confirme", masquerAdresses},  // adresses autorisées, ancienne valeur
	{"reglage_oidc", masquerAdresses},          // connexion unique
	{"utilisateur_oidc_delie", masquerValeurs}, // identifiant du compte chez le fournisseur
	{"blocage_", masquerJamaisBloquees},        // adresses jamais bloquées et leurs notes
	{"config_agent", masquerExpressions},       // expressions de masquage personnelles
	{"domotique", masquerAdresses},             // adresse qui a essayé un mauvais jeton
	{"webhook_refuse", masquerAdresses},        // adresse de l'envoyeur refusé
	{"webhook_entrant_", masquerAdresses},      // sources des webhooks entrants
}

// masquerLigneAudit : la ligne telle qu'un compte « lecture » la voit.
func masquerLigneAudit(l *ligneAudit) {
	for _, r := range auditReserve {
		if strings.HasPrefix(l.Action, r.debut) {
			r.masquer(l)
			return
		}
	}
}

// condAuditReserve : actions dont le contenu est masqué (SQL, sans
// paramètre : les débuts sont écrits ci-dessus). La recherche d'un compte
// « lecture » ne regarde pas leur contenu : trouver ou non une ligne
// laisserait deviner l'adresse masquée.
var condAuditReserve = func() string {
	var p []string
	for _, r := range auditReserve {
		p = append(p, `action LIKE '`+echapperLike(r.debut)+`%' ESCAPE '\'`)
	}
	return "(" + strings.Join(p, " OR ") + ")"
}()

// reAdresses : adresse e-mail, IPv4 et IPv6 (avec ou sans préfixe) dans un
// texte ou un document JSON. Large exprès : masquer une valeur de trop vaut
// mieux qu'en laisser passer une.
var (
	reAdresseMail = regexp.MustCompile(`[^\s"'<>,;:()|·\\]+@[^\s"'<>,;:()|·\\]+`)
	reIPv4        = regexp.MustCompile(`\d{1,3}(?:\.\d{1,3}){3}(?:/\d{1,2})?`)
	reIPv6        = regexp.MustCompile(`[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,}(?:\.\d{1,3}){0,3}(?:%\w+)?(?:/\d{1,3})?`)
)

func sansAdresses(s string) string {
	s = reAdresseMail.ReplaceAllString(s, masqueAudit)
	s = reIPv6.ReplaceAllStringFunc(s, func(x string) string {
		if !strings.Contains(x, "::") && strings.Count(x, ":") < 4 {
			return x // une heure (12:30:05), pas une adresse
		}
		return masqueAudit
	})
	return reIPv4.ReplaceAllString(s, masqueAudit)
}

// masquerAdresses : le texte reste, sans ses adresses.
func masquerAdresses(l *ligneAudit) {
	l.Objet, l.Avant, l.Apres = sansAdresses(l.Objet), sansAdresses(l.Avant), sansAdresses(l.Apres)
	if l.Action == "webhook_refuse" {
		l.Adresse = masquer(l.Adresse) // l'envoyeur, pas quelqu'un d'ici
	}
}

func masquer(s string) string {
	if s == "" {
		return ""
	}
	return masqueAudit
}

func masquerObjet(l *ligneAudit) {
	l.Objet = masquer(l.Objet)
	masquerValeurs(l)
}

func masquerValeurs(l *ligneAudit) { l.Avant, l.Apres = masquer(l.Avant), masquer(l.Apres) }

// masquerMail : « serveur · boîtes ou adresses » → « serveur · ••• ». Une
// boîte peut s'écrire sans « @ » : tout ce qui suit le nom est masqué. Le
// texte d'une erreur peut en citer une ; « fait » reste.
func masquerMail(l *ligneAudit) {
	if nom, _, ok := strings.Cut(l.Objet, " · "); ok {
		l.Objet = nom + " · " + masqueAudit
	} else {
		l.Objet = sansAdresses(l.Objet)
	}
	l.Avant = masquer(l.Avant)
	if l.Apres != "fait" {
		l.Apres = masquer(l.Apres)
	}
	if l.Action == "mail_envoi_refuse" {
		l.Adresse = masquer(l.Adresse) // l'envoyeur, pas quelqu'un d'ici
	}
}

// masquerCible : « sorte|détails » → « sorte|••• ».
func masquerCible(l *ligneAudit) {
	if sorte, _, ok := strings.Cut(l.Objet, "|"); ok {
		l.Objet = sorte + "|" + masqueAudit
	} else {
		l.Objet = masquer(l.Objet)
	}
	masquerValeurs(l)
}

// nombreExpressions : ce qu'un compte « lecture » voit à la place des
// expressions de masquage personnelles (SPEC § 625) : elles contiennent
// souvent le mot de passe ou le nom à cacher. Se lit pareil dans les deux
// langues.
func nombreExpressions(n int) string { return accorderTexte(fmt.Sprintf("%d expression(s)", n)) }

// masquerExpressions : configuration des agents sans ses expressions de
// masquage, y compris dans les lignes déjà écrites. Même nombre avant et
// après mais un texte différent : « ••• » dit que ça a changé.
func masquerExpressions(l *ligneAudit) {
	sansExpressions := func(s *string, ancienne json.RawMessage) json.RawMessage {
		if *s == "" {
			return nil
		}
		var doc map[string]json.RawMessage
		if json.Unmarshal([]byte(*s), &doc) != nil {
			*s = masqueAudit // texte coupé ou d'une autre forme
			return nil
		}
		v, ok := doc["masquage_perso"]
		if !ok {
			return nil
		}
		var exprs []string
		texte := masqueAudit
		if json.Unmarshal(v, &exprs) == nil {
			texte = nombreExpressions(len(exprs))
			var avant []string
			if json.Unmarshal(ancienne, &avant) == nil && len(avant) == len(exprs) && !slices.Equal(avant, exprs) {
				texte += " " + masqueAudit
			}
		}
		b, _ := json.Marshal(texte)
		doc["masquage_perso"] = b
		b, _ = json.Marshal(doc)
		*s = string(b)
		return v
	}
	sansExpressions(&l.Apres, sansExpressions(&l.Avant, nil))
}

// masquerJamaisBloquees : la page des flux bloqués montre à tous les
// adresses de la liste, mais les « jamais bloquées » (les adresses de
// l'administrateur, avec ses notes) à lui seul.
func masquerJamaisBloquees(l *ligneAudit) {
	for _, s := range []*string{&l.Avant, &l.Apres} {
		if *s == "" {
			continue
		}
		var doc map[string]json.RawMessage
		if json.Unmarshal([]byte(*s), &doc) != nil {
			*s = masqueAudit
			continue
		}
		if v := string(doc["exclus"]); v == "" || v == `""` {
			continue
		}
		doc["exclus"] = json.RawMessage(`"` + masqueAudit + `"`)
		b, _ := json.Marshal(doc)
		*s = string(b)
	}
}
