// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// balise : segments en texte lisible, ⟦genre|texte⟧ pour les morceaux colorés.
func balise(segs []segment) string {
	var b strings.Builder
	for _, s := range segs {
		if s.Genre == "" {
			b.WriteString(s.Texte)
		} else {
			fmt.Fprintf(&b, "⟦%s|%s⟧", s.Genre, s.Texte)
		}
	}
	return b.String()
}

// Coloration des messages (SPEC § 234) : un exemple par format courant.
func TestColorerFormats(t *testing.T) {
	cas := []struct{ msg, attendu string }{
		{`Accepted publickey for admin from 192.0.2.7 port 51022 ssh2`,
			`⟦ok|Accepted⟧ publickey for admin from ⟦ip|192.0.2.7⟧ port ⟦num|51022⟧ ssh2`},
		// Journal d'accès : méthode, chemin, code 2xx / 4xx, date entre crochets.
		{`198.51.100.23 - - [17/Dec/2026:11:21:52 +0100] "GET /cloud/index.php HTTP/2.0" 200 5124 "-" 0.182s`,
			`⟦ip|198.51.100.23⟧ - - ⟦pale|[17/Dec/2026:11:21:52 +0100]⟧ "⟦meth|GET⟧ ⟦chemin|/cloud/index.php⟧ HTTP/2.0" ⟦c2|200⟧ ⟦num|5124⟧ ⟦str|"-"⟧ ⟦num|0.182s⟧`},
		{`203.0.113.9 - - "POST /wp-login.php HTTP/1.1" 404 153`,
			`⟦ip|203.0.113.9⟧ - - "⟦meth|POST⟧ ⟦chemin|/wp-login.php⟧ HTTP/1.1" ⟦c4|404⟧ ⟦num|153⟧`},
		// clé=valeur : niveau, durée, code 5xx, URL.
		{`level=warn msg="retrying request" status=502 backoff=1.5s url=http://10.0.0.12:8080/health`,
			`⟦cle|level=⟧⟦avert|warn⟧ ⟦cle|msg=⟧⟦str|"retrying request"⟧ ⟦cle|status=⟧⟦c5|502⟧ ⟦cle|backoff=⟧⟦num|1.5s⟧ ⟦cle|url=⟧⟦chemin|http://10.0.0.12:8080/health⟧`},
		// « 200 duration » : l'unité « d » ne mange pas le mot suivant.
		{`status=200 duration=12ms size=2.1 KiB`,
			`⟦cle|status=⟧⟦c2|200⟧ ⟦cle|duration=⟧⟦num|12ms⟧ ⟦cle|size=⟧⟦num|2.1 KiB⟧`},
		// Méthode, chemin et code sans guillemets (journal d'une application).
		{`GET /api/sante 200 2ms, POST /x 1500`,
			`⟦meth|GET⟧ ⟦chemin|/api/sante⟧ ⟦c2|200⟧ ⟦num|2ms⟧, ⟦meth|POST⟧ ⟦chemin|/x⟧ ⟦num|1500⟧`},
		// JSON : clés, textes, niveau, code HTTP, UUID dans une chaîne.
		{`{"level":"error","msg":"db refused","status":503,"attempt":3}`,
			`{⟦cle|"level":⟧⟦err|"error"⟧,⟦cle|"msg":⟧⟦str|"db refused"⟧,⟦cle|"status":⟧⟦c5|503⟧,⟦cle|"attempt":⟧⟦num|3⟧}`},
		{`warning: hostname unknown does not resolve to address 198.51.100.77`,
			`⟦avert|warning:⟧ hostname unknown does not resolve to address ⟦ip|198.51.100.77⟧`},
		{`connect() failed (111: Connection refused), client: 192.0.2.44, upstream: "http://127.0.0.1:8080/status.php"`,
			`connect() ⟦err|failed⟧ (⟦num|111⟧: Connection ⟦err|refused⟧), ⟦cle|client:⟧ ⟦ip|192.0.2.44⟧, ⟦cle|upstream:⟧ "⟦chemin|http://127.0.0.1:8080/status.php⟧"`},
		{`mounted filesystem 3f1c2a4e-7b9d-4e21-a6c3-90d1e5f7b2c8 at 2026-12-17T10:21:44Z`,
			`mounted filesystem ⟦pale|3f1c2a4e-7b9d-4e21-a6c3-90d1e5f7b2c8⟧ at ⟦pale|2026-12-17T10:21:44Z⟧`},
		{`DHCPACK on 192.168.1.42 to 3c:22:fb:91:0e:7a via igb1`,
			`DHCPACK on ⟦ip|192.168.1.42⟧ to ⟦ip|3c:22:fb:91:0e:7a⟧ via igb1`},
		{`Connection from 2001:db8:4a1::15 port 52814`,
			`Connection from ⟦ip|2001:db8:4a1::15⟧ port ⟦num|52814⟧`},
		{`postfix/smtpd[23145]: CMD (/usr/local/bin/sauvegarde.sh --dest /mnt/nas).`,
			`postfix/smtpd⟦pale|[23145]⟧: CMD (⟦chemin|/usr/local/bin/sauvegarde.sh⟧ --dest ⟦chemin|/mnt/nas⟧).`},
		// Pas de couleur : chiffres collés à un mot, versions, heures.
		{`Started session-101.scope ssh2 x86_64 6.1.0-37 version 1.2.3 at 11:21:47, 22 days (attempt 1/5)`,
			`⟦ok|Started⟧ session-101.scope ssh2 x86_64 6.1.0-37 version 1.2.3 at 11:21:47, ⟦num|22⟧ days (attempt 1/5)`},
	}
	for _, c := range cas {
		segs := colorer([]segment{{Texte: c.msg}})
		if g := balise(segs); g != c.attendu {
			t.Errorf("%s\n obtenu  : %s\n attendu : %s", c.msg, g, c.attendu)
		}
		if joindre(segs) != c.msg {
			t.Errorf("texte changé : %q", joindre(segs))
		}
	}
	// Mot cherché (surligné) : laissé tel quel ; message trop long : sans couleur.
	if s := colorer([]segment{{Texte: "error", Marque: true}}); len(s) != 1 || s[0].Genre != "" {
		t.Errorf("mot cherché recoloré : %+v", s)
	}
	long := strings.Repeat("error 192.0.2.1 ", surlignageMax/16+1)
	if s := colorer([]segment{{Texte: long}}); len(s) != 1 || s[0].Genre != "" {
		t.Errorf("message trop long coloré : %d morceaux", len(s))
	}
}

// Texte quelconque (octets au hasard, UTF-8 cassé) : jamais de panique, le
// texte rendu est toujours le texte d'origine.
func TestColorerTexteQuelconque(t *testing.T) {
	for _, m := range []string{"", `"`, `""`, `"\`, "::", ":::::::", "[", "[]", "=", "a=", "0x", "/", "//", "http://", "é", "\xff\xfe192.0.2.1\xff",
		`{"a":`, strings.Repeat(`"x":`, 300), strings.Repeat("1.", 500), strings.Repeat("a:", 400)} {
		if g := joindre(colorer([]segment{{Texte: m}})); g != m {
			t.Errorf("%q → %q", m, g)
		}
	}
}

// JSON mis en forme (détail d'une ligne) : une clé par ligne, coloré ; rien
// pour un message qui n'est pas du JSON.
func TestJSONJoli(t *testing.T) {
	segs := jsonJoli(` {"level":"error","n":3,"l":[1,2]} `)
	want := "{\n  ⟦cle|\"level\":⟧ ⟦err|\"error\"⟧,\n  ⟦cle|\"n\":⟧ ⟦num|3⟧,\n  ⟦cle|\"l\":⟧ [\n    ⟦num|1⟧,\n    ⟦num|2⟧\n  ]\n}"
	if g := balise(segs); g != want {
		t.Errorf("obtenu :\n%s", g)
	}
	for _, m := range []string{"pas du JSON", `{"a":`, `"texte"`, "42", "{" + strings.Repeat(" ", jsonJoliMax) + "}"} {
		if s := jsonJoli(m); s != nil {
			t.Errorf("%.20q : %v", m, s)
		}
	}
}

// Page Logs : morceaux colorés posés en <span class="logs-…">, contenu
// toujours échappé, case « Coloration », JSON mis en forme dans le détail ;
// mode direct : mêmes morceaux dans « segs ».
func TestPageLogsColoration(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	_ = jx.Ecrire(context.Background(), []stockage.Ligne{
		{T: m.Add(-3 * time.Minute).UnixMilli(), Msg: `{"level":"error","msg":"<script>x</script>","status":503}`, Champs: map[string]string{"host": "web1", "container": "app", "level": "error"}},
		{T: m.Add(-2 * time.Minute).UnixMilli(), Msg: `Accepted publickey for admin from 192.0.2.7 port 51022 <b>`, Champs: map[string]string{"host": "web1", "unit": "ssh.service"}},
	})
	c, _ := b.premierAdmin("admin", mdpAdmin)
	code, corps, _ := b.get(c, "/logs?periode=1h")
	if code != 200 {
		t.Fatalf("code %d", code)
	}
	for _, attendu := range []string{
		`<span class="logs-ok">Accepted</span>`, `<span class="logs-ip"><a class="fiche-ip" href="/address?ip=192.0.2.7">192.0.2.7</a></span>`, `<span class="logs-num">51022</span> &lt;b&gt;`,
		`<span class="logs-c5">503</span>`, `<span class="logs-str">&#34;&lt;script&gt;x&lt;/script&gt;&#34;</span>`,
		`data-coloration-logs checked`, "Coloration",
		`<div class="logs-json"><b>Message JSON, mis en forme</b><pre class="logs-msg">{` + "\n  " + `<span class="logs-cle">&#34;level&#34;:</span>`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	// Compte en lecture : l'adresse reste du texte, la fiche est réservée aux
	// administrateurs (SPEC § 562).
	if _, lu, _ := b.get(b.connecterLecture(t), "/logs?periode=1h"); !strings.Contains(lu, `<span class="logs-ip">192.0.2.7</span>`) || strings.Contains(lu, "/address") {
		t.Error("compte en lecture : lien vers la fiche")
	}
	if strings.Contains(corps, "<script>x") || strings.Contains(corps, "<b>") && strings.Contains(corps, "51022</span> <b>") {
		t.Error("contenu d'un log non échappé")
	}

	f, _ := lireFiltresLogs(map[string][]string{"periode": {"1h"}}, m)
	rep, err := b.c.lignesDepuis(context.Background(), f, m.Add(-10*time.Minute).UnixMilli(), m, nil)
	if err != nil || len(rep.Lignes) != 2 {
		t.Fatalf("direct : %+v %v", rep, err)
	}
	j, _ := json.Marshal(rep.Lignes)
	for _, attendu := range []string{`["Accepted","ok"]`, `["192.0.2.7","ip"]`, `["503","c5"]`} {
		if !strings.Contains(string(j), attendu) {
			t.Errorf("direct : %s absent de %s", attendu, j)
		}
	}
}

// TestMesureColoration (MESURE_COLORATION=1) : coût de la coloration pour
// une page de logs (lignes variées, 160 octets en moyenne).
//
//	MESURE_COLORATION=1 go test ./internal/server/console -run TestMesureColoration -v
func TestMesureColoration(t *testing.T) {
	if os.Getenv("MESURE_COLORATION") == "" {
		t.Skip("MESURE_COLORATION non défini")
	}
	modeles := []string{
		`198.51.100.%d - - [17/Dec/2026:11:21:52 +0100] "GET /nextcloud/index.php/apps/files HTTP/2.0" 200 5124 "-" "Mozilla/5.0 (X11; Linux x86_64)" 0.182s`,
		`time="2026-12-17T10:21:46Z" level=warn msg="retrying request" attempt=%d backoff=1.5s service=api@docker url=http://10.0.0.12:8080/health`,
		`{"time":"2026-12-17T10:21:44Z","level":"error","msg":"database connection refused","db":"postgres:5432","attempt":%d,"request_id":"7f3c9a2e-1b4d-4e8a-9c61-2f0d5e8b7a14"}`,
		`Accepted publickey for admin from 192.0.2.%d port 51022 ssh2`,
		`Started session-%d.scope - Session 101 of User root.`,
	}
	var msgs []string
	octets := 0
	for i := range 500 {
		m := fmt.Sprintf(modeles[i%len(modeles)], i)
		msgs = append(msgs, m)
		octets += len(m)
	}
	const tours = 20
	var avant, apres runtime.MemStats
	runtime.ReadMemStats(&avant)
	debut := time.Now()
	morceaux := 0
	for range tours {
		for _, m := range msgs {
			morceaux += len(colorer([]segment{{Texte: m}}))
		}
	}
	d := time.Since(debut) / tours
	runtime.ReadMemStats(&apres)
	t.Logf("mémoire allouée (libérée aussitôt) : %d Kio par page", (apres.TotalAlloc-avant.TotalAlloc)/tours/1024)
	t.Logf("500 lignes (%d Kio) : %.1f ms par page, %.1f µs par ligne, %d morceaux par page", octets/1024,
		float64(d.Microseconds())/1000, float64(d.Microseconds())/500, morceaux/tours)
	debut = time.Now()
	for range tours {
		for _, m := range msgs {
			if strings.HasPrefix(m, "{") {
				jsonJoli(m)
			}
		}
	}
	t.Logf("JSON mis en forme (100 lignes JSON) : %.1f ms par page", float64(time.Since(debut).Microseconds())/1000/tours)
}
