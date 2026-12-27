# Warigari · Français

[English](../README.md) · [한국어](ko.md) · [简体中文](zh-Hans.md) · [हिन्दी](hi.md) · [Español](es.md) · [Français](fr.md) · [Installation](install.md) · [Guide UI](ui-guide.md) · [Contrat CLI](contracts/cli.md) · [Migration](device-migration.md) · [Automatisation](automation-guide.md) · [Contribuer](../CONTRIBUTING.md)

Warigari rend l’organisation des projets portable entre plusieurs machines. L’outil analyse les dossiers locaux, organise les dépôts Git sans écraser de fichiers, synchronise le catalogue via un dépôt GitHub privé ou des archives hors ligne et restaure les espaces de travail sur un autre poste à partir de plans vérifiés.

Version actuelle : `v1.38.0` (MIT). Plateformes : Linux, macOS et Windows (x64, ARM64).

## Fonctionnalités principales

- **Espaces de travail et découverte** — Plusieurs espaces de travail avec une valeur par défaut par machine ; l’analyse s’arrête à chaque dépôt Git, respecte `.warigariignore` et enregistre des clones GitHub (forks inclus) et GitLab.com.
- **Organisation locale sûre** — Déplacements de catégories et de dépôts, suppression en conservant les fichiers, quarantaine récupérable, résolution de conflits et historique persistant avec reprise et annulation, sans jamais écraser un dossier existant.
- **Opérations Git** — `status`, `clone`, `fetch`, `pull` fast-forward uniquement et `push` standard en sélection ou par lot, plus revue avant première publication. Aucun force-push, auto-stash, auto-merge ni auto-rebase.
- **Synchronisation et passation** — Dépôt GitHub privé avec envoi/téléchargement manuel, téléchargement automatique, envoi automatique optionnel, revue des conflits par entrée, sessions de travail et profils de restauration épinglés sur des commits exacts.
- **Configuration de poste et transfert hors ligne** — Configuration reprenable (jusqu’à 2 048 projets par groupes de 128), contrôle d’état et comparaison des emplacements, mise à jour de l’espace avec reprise des projets en échec, import/export `.repos` et archives ZIP Git complètes ou incrémentales.
- **Environnements et coffre-fort** — Inspection des runtimes (`node`, `python`, `bun`, `go`), installations `mise` isolées, activation via `.warigari-environment.json` (`environment shell`/`exec`) et coffre-fort chiffré adossé au trousseau du système.
- **CLI, UI locale et automatisation** — Commandes équivalentes `wrgr`/`warigari`, interface web Svelte intégrée (`wrgr ui`, en `en`, `ko`, `zh-Hans`, `hi`, `es` et `fr`), exécution JSON stricte validée par schémas et mises à jour vérifiées pour npm, pnpm, Bun et archives directes.

Le transfert de fichiers non commités entre machines est hors périmètre.

## Installation et compilation depuis les sources

Utilisez les archives directes depuis GitHub Releases ou compilez depuis les sources. Le lanceur des paquets globaux requiert Node.js `>=24` ; les exécutables ZIP directs embarquent l’UI et ne nécessitent ni Node.js ni Go. Git et `gh` ne servent qu’aux opérations Git et GitHub.

```sh
# Vérifier et appliquer une mise à jour
wrgr upgrade --check
wrgr upgrade --yes

# Compiler et lancer depuis les sources (Go 1.27.5, Node.js >=24, Bun 1.4.5)
bun install --frozen-lockfile
bun run build
bun run cli version --json
bun run cli ui
```

Sans navigateur, lancez `bun run cli ui --no-open` puis ouvrez le fichier privé affiché dans le terminal (ne le partagez pas). Voir [install.md](install.md).

## Commandes courantes

```sh
# Espace de travail et découverte
bun run cli workspace create --name Default --root /absolute/existing/projects --plan --json
bun run cli plan apply plan_<uuid> --json --non-interactive
bun run cli scan --workspace ws_<uuid> --json

# Synchronisation et restauration
bun run cli sync connect --repository owner/private-catalog --plan --json
bun run cli sync upload --plan --json
bun run cli sync download --plan --json
bun run cli workspace attach --workspace ws_<uuid> --root /absolute/existing/projects --plan --json

# Configuration, mise à jour, état et transfert hors ligne
wrgr setup inspect --json
wrgr workspace update -w ws_<uuid> --check --json
wrgr workspace health --workspace ws_<uuid> --locations --json
wrgr transfer export --workspace ws_<uuid> --repo repo_<uuid> --output dev.warigari --json
wrgr environment inspect --workspace ws_<uuid> --repo repo_<uuid> --json

# Automatisation JSON
bun run cli schema --json --non-interactive
bun run cli request --file request.json --json --non-interactive
```

## Vérification et documentation

```sh
bun run check
bun run test
bunx playwright install chromium
bun run test:e2e
```

Les tests utilisent des dossiers temporaires et des transports Git locaux. Pour la documentation complète, consultez le [README en anglais](../README.md), le [guide UI](ui-guide.md), le [contrat CLI](contracts/cli.md), le [guide de migration](device-migration.md) et le [guide d’automatisation](automation-guide.md). Licence : [MIT](../LICENSE).
