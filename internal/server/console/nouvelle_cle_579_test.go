// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/signature"
)

// Document « nouvelle clé » collé dans Mises à jour des agents (SPEC § 579) :
// signé par la clé actuelle, avec le code 2FA, puis retiré.
func TestPageNouvelleCle(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/updates")
	pub, priv, _ := ed25519.GenerateKey(nil)
	_, autre, _ := ed25519.GenerateKey(nil)
	k, _ := signature.NouvellePrivee()
	cle, _ := k.Publique()
	empreinte := majagent.EmpreinteCle(cle)
	document := func(p ed25519.PrivateKey) string {
		a, err := signature.SignerAnnonce(p, cle)
		if err != nil {
			t.Fatal(err)
		}
		brut, _ := json.Marshal(a)
		return string(brut)
	}
	envoyer := func(action, doc string) string {
		b.post(c, "/updates", url.Values{"csrf": {csrf}, "action": {action}, "document": {doc}})
		_, corps, _ := b.get(c, "/updates")
		return corps
	}
	b.h.avancer(31 * time.Second)
	b.post(c, "/updates", url.Values{"csrf": {csrf}, "action": {"cles"}, "cles": {base64.StdEncoding.EncodeToString(pub)}, "code": {b.code(secret)}})
	for nom, doc := range map[string]string{"autre clé": document(autre), "vide": "", "illisible": "{"} {
		if corps := envoyer("nouvelle_cle", doc); strings.Contains(corps, empreinte) {
			t.Errorf("%s : accepté", nom)
		}
	}
	if corps := envoyer("nouvelle_cle", document(priv)); !strings.Contains(corps, empreinte) || !strings.Contains(corps, "nouvelle_cle_retirer") {
		t.Fatal("nouvelle clé pas affichée")
	}
	// Mode administration fermé, sans code : rien ne change.
	b.h.avancer(DureeModeAdmin + time.Minute)
	if corps := envoyer("nouvelle_cle_retirer", ""); !strings.Contains(corps, empreinte) {
		t.Error("retirée sans code 2FA")
	}
	b.post(c, "/updates", url.Values{"csrf": {csrf}, "action": {"nouvelle_cle_retirer"}, "code": {b.code(secret)}})
	if _, corps, _ := b.get(c, "/updates"); strings.Contains(corps, empreinte) {
		t.Error("nouvelle clé pas retirée")
	}
}
