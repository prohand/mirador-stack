// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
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

// Publier à la main avec les nouvelles signatures (SPEC § 580) : gardées avec
// la version ; un fichier abîmé est refusé ; sans fichier, comme avant.
func TestPublierAvecSignatures(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.Donnees = t.TempDir()
	c, secret := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/updates")
	pub, priv, _ := ed25519.GenerateKey(nil)
	b.h.avancer(31 * time.Second)
	b.post(c, "/updates", url.Values{"csrf": {csrf}, "action": {"cles"}, "cles": {base64.StdEncoding.EncodeToString(pub)}, "code": {b.code(secret)}})
	binaire := []byte("agent d'essai")
	h := sha256.Sum256(binaire)
	k, _ := signature.NouvellePrivee()
	for i, cas := range []struct {
		signatures string
		publie     bool
	}{{"", true}, {"bon", true}, {`{"p384":"x"}`, false}} {
		m := protocole.Manifeste{Version: fmt.Sprintf("1.0.%d", i+1), Architecture: "amd64", SHA256: hex.EncodeToString(h[:]), Taille: int64(len(binaire))}
		m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, m.MessageSigne()))
		if cas.signatures == "bon" {
			s, _ := k.Signer(m.MessageSigne())
			brut, _ := json.Marshal(s)
			cas.signatures = string(brut)
		}
		manifeste, _ := json.Marshal(m)
		var corps bytes.Buffer
		mw := multipart.NewWriter(&corps)
		_ = mw.WriteField("csrf", csrf)
		for champ, contenu := range map[string]string{"manifeste": string(manifeste), "binaire": string(binaire), "signatures": cas.signatures} {
			if contenu != "" {
				w, _ := mw.CreateFormFile(champ, champ)
				_, _ = w.Write([]byte(contenu))
			}
		}
		_ = mw.Close()
		r, _ := http.NewRequest(http.MethodPost, b.srv.URL+"/updates/publish", &corps)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		rep, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = rep.Body.Close()
		var garde string
		err = b.db.QueryRow(`SELECT signatures FROM versions_binaires WHERE version = ?`, m.Version).Scan(&garde)
		if (err == nil) != cas.publie || (cas.publie && garde != cas.signatures) {
			t.Errorf("version %s : %v, signatures gardées %d octets sur %d", m.Version, err, len(garde), len(cas.signatures))
		}
	}
}
