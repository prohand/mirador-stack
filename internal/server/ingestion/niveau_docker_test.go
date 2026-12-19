// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"net/http"
	"testing"

	"mirador-stack/internal/protocole"
)

// Niveau deviné des lignes Docker (SPEC § 247) : formats courants reconnus,
// et surtout aucun niveau inventé pour du texte ordinaire.
func TestNiveauDocker(t *testing.T) {
	cas := []struct{ msg, veut string }{
		// 1. clé de niveau
		{`time="2026-12-19T10:00:00Z" level=error msg="connexion refusée"`, "err"},
		{`ts=2026-12-19 lvl=warn caller=main.go:12 msg=lent`, "warning"},
		{`{"level":"info","msg":"démarré"}`, "info"},
		{`{"time":"…","level":"ERROR","message":"x"}`, "err"},
		{`{"severity": "WARNING", "message": "disque"}`, "warning"},
		{`{"log.level":"debug","message":"x"}`, "debug"},
		{`{"level":50,"time":1,"msg":"pino"}`, "err"},
		{`{"level":30,"msg":"pino"}`, "info"},
		{`{"loglevel":"fatal"}`, "crit"},
		{`{"levels":"error"}`, ""}, // pas la clé « level »
		{`{"severity":3}`, ""},     // numérique seulement pour « level »
		// 2. klog
		{`E1219 10:00:00.123456       1 controller.go:12] échec`, "err"},
		{`W1219 10:00:00.123456       1 x.go:1] lent`, "warning"},
		{`I1219 10:00:00.123456       1 x.go:1] ok`, "info"},
		// 3. mot de niveau
		{`2026/12/19 10:00:00 [error] 29#29: *1 connect() failed`, "err"},
		{`2026/12/19 10:00:00 [warn] 29#29: conflicting server name`, "warning"},
		{`2026-12-19 10:00:00.123 ERROR 1 --- [main] o.s.Boot : échec`, "err"},
		{`2026-12-19 10:00:00  WARN 1 --- [main] lent`, "warning"},
		{`ERROR:root:Traceback`, "err"},
		{`[INFO] serveur prêt`, "info"},
		{`10:00AM ERR échec de connexion`, "err"},
		{`10:00AM INF démarré`, "info"},
		{`Error: connect ECONNREFUSED 127.0.0.1:5432`, "err"},
		{`panic: runtime error: invalid memory address`, "crit"},
		{`2026-12-19 10:00:00.000 UTC [1] FATAL:  password authentication failed`, "crit"},
		{`2026-12-19 10:00:00.000 UTC [1] WARNING:  could not open statistics file`, "warning"},
		// rien de sûr : pas de niveau
		{`GET /api/ERROR HTTP/1.1 200`, ""},
		{`10.0.0.1 - - [19/Dec/2026:10:00:00 +0000] "GET / HTTP/1.1" 500 12`, ""},
		{`0 errors, 2 warnings`, ""},
		{`connection error, retrying`, ""},
		{`ERROR404 code`, ""},
		{`starting worker`, ""},
		{``, ""},
		{"une phrase très longue " + string(make([]byte, 200)) + " ERROR loin", ""},
	}
	for _, c := range cas {
		if got := niveauDocker(c.msg); got != c.veut {
			t.Errorf("niveauDocker(%q) = %q, veut %q", c.msg, got, c.veut)
		}
	}
}

func BenchmarkNiveauDocker(b *testing.B) {
	msgs := []string{
		`10.0.0.1 - - [19/Dec/2026:10:00:00 +0000] "GET /index.html HTTP/1.1" 200 512 "-" "Mozilla/5.0 (X11; Linux x86_64)"`,
		`time="2026-12-19T10:00:00Z" level=error msg="connexion refusée" component=db attempt=3`,
		`{"ts":1734600000,"caller":"srv/main.go:42","msg":"requête traitée","duree_ms":12,"level":"info"}`,
		`2026-12-19 10:00:00.123  INFO 1 --- [nio-8080-exec-1] o.s.web.servlet.DispatcherServlet : Completed initialization`,
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = niveauDocker(msgs[i%len(msgs)])
	}
}

// À la réception : une ligne Docker sans niveau reçoit le niveau deviné ;
// un niveau déjà donné et les lignes du journal ne sont pas touchés.
func TestNiveauDockerReception(t *testing.T) {
	b := nouveauBanc(t, nil)
	corps := `{"_msg":"level=error msg=échec","job":"docker","container":"web"}
{"_msg":"ERROR ignoré","job":"docker","container":"web","level":"info"}
{"_msg":"ERROR dans le journal","job":"journal","unit":"x.service"}
{"_msg":"démarré","job":"docker","container":"web"}`
	if w := b.envoyer(protocole.CheminLogs, tokenPC, "", []byte(corps)); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	veut := []string{"err", "info", "", ""}
	if len(b.mem.Lignes) != len(veut) {
		t.Fatal(len(b.mem.Lignes))
	}
	for i, l := range b.mem.Lignes {
		if l.Champs["level"] != veut[i] {
			t.Errorf("ligne %d (%q) : niveau %q, veut %q", i, l.Msg, l.Champs["level"], veut[i])
		}
	}
}
