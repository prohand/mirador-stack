# Venir d'une autre supervision

Guides pour installer mirador **à côté** d'une supervision existante
(VictoriaMetrics, VictoriaLogs, Grafana, vmalert, Alertmanager, Alloy…),
comparer, puis arrêter l'ancienne. Ils décrivent une installation réelle
(réseau Docker `obs`, nginx sur l'hôte, adresses `172.30.0.x`) : à adapter.

Nouvelle installation, sans ancienne supervision : [../demarrage-rapide.md](../demarrage-rapide.md).

| Étape | Guide |
|---|---|
| 1. Installer mirador en parallèle (même réseau Docker, nginx) | [installation-en-parallele.md](installation-en-parallele.md) |
| 2. Importer les règles vmalert / Prometheus | *Règles › Importer* (rapport exacte / approchée / impossible) |
| 3. Garder le mode ombre et comparer les alertes | *Alertes › Envois* (statut « ombre ») |
| 4. Basculer les agents | [deploiement-agents.md](deploiement-agents.md) (essai : [installation-agent.md](installation-agent.md)) |
| 5. Collecteur du réseau local à la place d'Alloy / unpoller | [bascule-collecteur.md](bascule-collecteur.md) |
| 6. Arrêter l'ancienne supervision | [bascule-finale.md](bascule-finale.md) |
| Olvid : essai du daemon avant la bascule | [test-olvid.md](test-olvid.md) |
