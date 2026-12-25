// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"encoding/json"
	"strings"
)

// Commandes à coller une fois, sur n'importe quelle machine, pour préparer
// Stalwart (SPEC § 379) : ses écrans demanderaient de cocher un par un quinze
// droits et une trentaine d'événements. mirador ne les lance jamais lui-même :
// il n'a pas, et ne demande pas, le mot de passe d'administration.

func vrais(l []string) map[string]bool {
	m := map[string]bool{}
	for _, x := range l {
		m[x] = true
	}
	return m
}

func commandeStalwart(adresse, filtre string, appels ...any) string {
	b, err := json.Marshal(map[string]any{"using": []string{"urn:ietf:params:jmap:core", "urn:stalwart:jmap"}, "methodCalls": appels})
	if err != nil {
		return ""
	}
	// Entre apostrophes : aucune dans ce JSON (l'adresse est vérifiée, le reste
	// est écrit ici), mais mieux vaut ne pas en dépendre.
	corps := strings.ReplaceAll(string(b), "'", `\u0027`)
	return "curl -sS -u admin " + adresse + "/jmap/ -H 'Content-Type: application/json' -d '" + corps + "'" + filtre
}

// CommandeCle : crée une clé qui n'a que ces droits, et l'affiche.
func CommandeCle(adresse string, action bool) string {
	nom, droits := "mirador", DroitsLecture
	if action {
		nom, droits = "mirador actions", append(append([]string{}, DroitsLecture...), DroitsAction...)
	}
	return commandeStalwart(adresse, ` | grep -oE '"secret":"[^"]*"|"description":"[^"]*"|"type":"[^"]*"'`, []any{"x:ApiKey/set", map[string]any{"create": map[string]any{
		"k": map[string]any{"description": nom, "permissions": map[string]any{"@type": "Replace", "permissions": vrais(droits)}}}}, "0"})
}

// CommandeEvenements : Stalwart envoie ces événements, signés, à cette adresse.
func CommandeEvenements(adresse, url, secret string) string {
	return commandeStalwart(adresse, "", []any{"x:WebHook/set", map[string]any{"create": map[string]any{
		"h": map[string]any{"url": url, "level": "trace", "throttle": 5000, "discardAfter": 3600000, "eventsPolicy": "include", "events": vrais(EvenementsStalwart),
			"signatureKey": map[string]any{"@type": "Value", "secret": secret}}}}, "0"},
		[]any{"x:Action/set", map[string]any{"create": map[string]any{"r": map[string]any{"@type": "ReloadSettings"}}}, "1"})
}
