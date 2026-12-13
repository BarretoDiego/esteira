# Esteira

CI/CD pessoal da SelfStream Hub, com monitor e painel em três clientes: web (servida pelo próprio servidor, também instalável como PWA), desktop (shell Tauri da Suite, `desktop/`) e mobile (Expo, `mobile/`). Você faz `git push` para o homelab; a Esteira builda em containers isolados, faz o deploy, espelha para o GitHub ou Bitbucket e publica o status do commit. O que já foi buildado (no Mac ou no homelab) não roda de novo.

- **Porta:** `8580` na tailnet (`tailscale serve` → `127.0.0.1:4580`).
- **Dados:** `ESTEIRA_DATA_DIR` (padrão `<SUITE_DATA_ROOT>/esteira`).
- **Linguagem:** Go; um binário só (`esteira serve` no homelab, `esteira run` no Mac).

## Como não builda duas vezes

A chave de um build é `(repo, job, tree SHA)`. O tree muda só quando o conteúdo muda, e o `.esteira.yml` faz parte dele. Um amend só de mensagem, um commit vazio, um rebase sem conflito ou uma tag no mesmo commit reaproveitam o build. O deploy segue a mesma regra por `(repo, deploy, tree)`.

| Situação | O que acontece |
|---|---|
| `esteira run` no Mac, depois `git push esteira` | o servidor acha o atestado do Mac e não rebuilda esse job |
| tag `v1.2.0` no commit já buildado da `main` | o build é reaproveitado; o deploy de tag roda com o artefato existente |
| push para o homelab com espelho configurado | o homelab builda, faz o deploy, empurra o ref para o forge e publica `esteira/<job>`; o gate do forge vê o status e pula |
| job `darwin/*` empurrado para o homelab | fica `skipped` até alguém rodar `esteira run` no Mac |

## Receita (`.esteira.yml`)

```yaml
version: 1
jobs:
  ci:
    platform: linux/amd64          # linux/{amd64,arm64} em container; darwin/arm64 nativo no Mac
    image: golang:1.24-bookworm    # obrigatório para linux; fixe a versão
    run: |
      go test ./...
      go build -o dist/app ./cmd/app
    caches: [/go/pkg/mod, /root/.cache/go-build]   # volumes por repo+plataforma
    artifacts: [dist]              # empacotados e guardados por SHA-256
    network: true                  # padrão; false = --network none
    cpus: 8                        # padrão: ESTEIRA_JOB_CPUS
    memory: 8g                     # padrão: ESTEIRA_JOB_MEMORY
    timeout: 45m
    on: {branches: [main, "feat/*"], tags: ["v*"]}   # omitido = todo branch e tag
deploy:
  prod:
    needs: ci                      # ou uma lista: [ci, mac]; recebe os artefatos de todos
    image: alpine:3.20
    secrets: [deploy_key]          # arquivos em $ESTEIRA_SECRETS_DIR (/run/secrets)
    on: {branches: [main]}         # obrigatório: deploy nunca roda sem gatilho explícito
    run: ./scripts/deploy.sh
```

Um deploy roda só quando todos os jobs de `needs` rodaram neste pipeline e ficaram verdes (reaproveitado conta como verde). Os artefatos de cada um são extraídos no workspace na ordem da lista; em conflito de caminho, o último vence. `ESTEIRA_BUILD_RUN` traz os ids dessas runs separados por espaço.

Em vez de `run`, um job ou deploy pode ter `steps` (cada um com `name` e `run`). Cada step aparece separado nos clientes, com status, duração e o próprio log, e o primeiro que falha encerra o job:

```yaml
    steps:
      - name: Testes
        run: go test -json ./... | go-junit-report > out/junit.xml
      - name: Build
        run: go build -o dist/app ./cmd/app
    reports: [out/*.xml, "**/TEST-*.xml"]   # JUnit: total, falhas e testes quebrados no painel
```

Dentro de um step, subtarefas aparecem como grupos (aninhados até 3 níveis), cada um com status, duração e o próprio trecho do log. Num `run:` use `esteira_group "Nome"` e `esteira_endgroup`; um script qualquer pode imprimir `##[esteira-group <unix> <nome>]` / `##[esteira-endgroup <unix>]` ou a sintaxe do GitHub `::group::<nome>` / `::endgroup::`. Grupos abertos quando o step termina são fechados com o status dele.

Variáveis em todo job: `CI`, `ESTEIRA_REPO`, `ESTEIRA_JOB`, `ESTEIRA_REF`, `ESTEIRA_BRANCH`/`ESTEIRA_TAG`, `ESTEIRA_COMMIT`, `ESTEIRA_TREE`, `ESTEIRA_RUN_ID`. Exemplo real: [examples/homelab-agent.esteira.yml](examples/homelab-agent.esteira.yml).

## Pipelines, como no GitHub Actions

Cada atualização de ref (push, reexecução, disparo manual ou `esteira run` no Mac) vira um **pipeline**, equivalente ao "workflow run". Ele agrupa os jobs, os deploys e o resultado dos espelhos. Os clientes mostram:

- **Execuções:** lista de pipelines com status, commit, gatilho, quantos jobs foram reaproveitados e a duração.
- **Detalhe:** grafo Build → Espelhos → Deploy. Em cada job, os steps com log por step (acompanhando ao vivo durante a execução), o relatório de testes e o download do artefato. Ações: reexecutar, reexecutar forçado (rebuilda mesmo com atestado) e cancelar.
- **Receitas:** jobs de cada ref, onde podem rodar, se o tree já foi buildado, e o botão "Executar agora" (`workflow_dispatch`).
- **Runners:** o homelab (capacidade, ocupação, fila) e os aparelhos que já reportaram builds.
- **Insights:** execuções por dia, taxa de sucesso, p50/p90 por job e o tempo economizado pelo reuso.
- **Configuração:** repos, espelhos, aparelhos, nomes dos segredos (os valores nunca saem do host) e o tap Homebrew.

Ordem de um pipeline: builds → espelhos e status dos builds no forge → deploys → status dos deploys (`esteira/deploy-<nome>`). Assim um deploy como `gh release create --target <sha>` já encontra o commit no forge. Se algum build falhar ou for cancelado, o espelho e os status saem do mesmo jeito e nenhum deploy roda. Uma reexecução de commit antigo nunca empurra o espelho para trás: o push para o forge só acontece quando o commit ainda é a ponta do ref.

Reexecutar e "Executar agora" devolvem o id do pipeline novo (`{"pipelineId": ...}`), criado na hora como `queued`; cancelar um pipeline ainda na fila encerra ele sem rodar nada. No `esteira run`, cada job aparece no pipeline local assim que começa e o log sobe a cada 2 s, então passos, grupos e o log ao vivo funcionam como nos jobs do servidor. Um job `darwin/*` que o servidor pulou aparece como "aguardando o Mac" e aponta para a execução local do mesmo tree, quando existe. Cancelar uma execução local (`esteira run`) grava o pedido no pipeline: o `esteira run` consulta a cada 3 s enquanto um job roda, mata o processo (ou o container), reporta o job como `canceled` e não roda os seguintes.

## Homebrew

A Esteira mantém um tap (`homebrew-tap`, só leitura) com uma fórmula por entrada `homebrew:` das receitas. Quando um pipeline de tag fica verde, ela extrai os binários dos artefatos de cada plataforma, guarda em `releases/<sha256>/` e grava a fórmula (versão = tag sem o `v`):

```yaml
homebrew:
  - name: minha-ferramenta
    bin: minha-ferramenta
    desc: O que ela faz
    license: MIT
    on: {tags: ["v*"]}
    assets:
      darwin/arm64: {job: mac, path: dist/minha-ferramenta-darwin-arm64}
      linux/amd64: {job: ci, path: dist/minha-ferramenta-linux-amd64}
```

```sh
brew tap esteira/esteira https://<host>:8580/git/homebrew-tap.git
brew install esteira/esteira/minha-ferramenta
```

O `brew` não manda token. Por isso o tap e os downloads (`/dl/...`) aceitam também quem chega pela tailnet com o login listado em `ESTEIRA_TAP_TAILNET_USERS`; o `tailscale serve` grava esse cabeçalho e sobrescreve um valor forjado (testado). Processos no próprio homelab que chamem `127.0.0.1:4580` direto conseguem forjar o cabeçalho; os arquivos expostos assim são só os binários publicados no tap.

## Limpeza de disco

Na partida e a cada hora o servidor coleta o que não é mais necessário (`esteira admin gc` roda na hora e mostra o que liberou; o mesmo botão "Limpar agora" está na Configuração da web e nos Ajustes do mobile):

- **Artefatos** (`blobs/`): ficam os dos `ESTEIRA_KEEP_ARTIFACTS` (3) builds de sucesso mais recentes de cada job e qualquer um usado por uma execução dos últimos `ESTEIRA_KEEP_DAYS` (7) dias. Um build cujo artefato foi apagado deixa de valer como atestado: o job é rebuildado em vez de entregar ao deploy um arquivo que não existe.
- **Releases** (`releases/`): ficam só as que as fórmulas atuais do tap apontam.
- **Logs** (`runs/*.log`): apagados após `ESTEIRA_KEEP_LOG_DAYS` (30) dias; os registros das execuções ficam.
- **Trabalho** (`work/`): pastas com mais de 24 h (sobras de um crash) e pushes em spool com mais de 1 h.
- **Docker** (só no Linux): `docker image prune -f` (só imagens órfãs; nunca `-a` nem volumes) e remoção dos volumes de cache de repos que não existem mais.

Arquivos com menos de 1 h nunca são apagados, para não pegar um artefato enviado antes do relatório da execução.

## Git, Jujutsu e outros forges

O servidor guarda repositórios git puros e fala o protocolo smart HTTP do git. Quem usa Jujutsu (`jj`) num repo colocado com git empurra com `jj git push --remote esteira` e nada muda no servidor: o jj grava commits git comuns, e a chave de build é o tree, que não muda quando o jj reescreve a descrição ou o id do change. GitHub, Bitbucket ou um Forgejo/Gitea próprio entram como espelhos SSH.

## Segurança

- **Builds em Docker rootless** de um usuário de sistema `esteira`, que não está no grupo `docker`. Root no container é um uid subordinado sem privilégio no host. Cada container roda com `--cap-drop ALL` (só as capabilities de dono de arquivo e setuid de volta), `no-new-privileges`, limite de PIDs, CPU e memória, `/tmp` em tmpfs e sem socket do Docker.
- **Segredos só no deploy.** Jobs de build nunca recebem segredos: uma dependência comprometida no build não lê a chave de deploy. Os segredos ficam em `secrets/<repo>/` ou `secrets/_global/` (0600) e entram no deploy como bind read-only.
- **Fonte sem `.git`.** O workspace é um `git archive` do commit, extraído com recusa de caminhos e symlinks que saem da pasta.
- **Caches isolados** por repo e plataforma, para um projeto não envenenar o cache de outro.
- **Rede:** o servidor só ouve em loopback; a tailnet chega via `tailscale serve`. Como toda requisição chega de loopback, loopback não vale como confiança: `/v1/admin/*` responde 404 na porta TCP.
- **Administração** só pelo socket unix `admin.sock` (0600): `sudo -u esteira esteira admin ...`.
- **Dispositivos:** Pairing v2 do kit (QR/URI com segredo efêmero, código de 6 dígitos, token por aparelho guardado só como hash). No Mac o token fica no Keychain e o git o recebe pelo credential helper (`esteira credential`), nunca no `.git/config`.
- **Espelhos:** só por SSH, com chave de deploy por repo e `known_hosts` fixado (`StrictHostKeyChecking=yes`). Tokens de status são segredos nomeados, nunca entram em URL.
- **systemd:** `ProtectSystem=strict`, `NoNewPrivileges`, sem capabilities, `MemoryMax=512M` para o controlador.

## Instalação no homelab

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o esteira ./cmd/esteira
# copie esteira + deploy/ para o host e rode como root:
SUITE_DATA_ROOT=/mnt/data/suite ./deploy/install-linux.sh
```

O script é idempotente. Ele cria o usuário, as subuids, o Docker rootless com rede `pasta` e `data-root` no disco de dados, o serviço systemd e o `tailscale serve --https=8580`.

## Uso

```sh
# homelab: criar o destino de push e gerar o pareamento
sudo -u esteira esteira admin repo-add meu-repo
sudo -u esteira esteira admin pair            # imprime esteira login '<uri>'

# Mac
esteira login 'esteira://pair?...'            # mostra o código; aprove no homelab:
#   sudo -u esteira esteira admin pending && sudo -u esteira esteira admin approve <id>
cd meu-repo && esteira remote add meu-repo
esteira run                 # roda os jobs que esta máquina suporta e reporta
esteira run --deploy        # idem, com os deploys do branch atual
git push esteira main       # o homelab builda/reaproveita, faz o deploy e espelha
esteira runs ; esteira logs -f <id>
```

### Inventário de repositórios

```sh
esteira discover --root ~/Developer --months 12 > esteira-inventario.json
```

O inventário usa os refs Git locais. Ele lista arquivos de CI versionados no
`HEAD`, ferramentas detectadas, submódulos e refs em que existe uma receita
`.esteira.yml`. Use `--author <regex>` para filtrar a atividade por autor.

Jobs Linux usam uma imagem compatível com as ferramentas do projeto. A receita
é versionada no repositório e aponta para os artefatos gerados pelo build.
Para projetos Go + Node.js, monte a imagem no Docker rootless da Esteira.

```sh
docker build -t esteira-builder-node22-go127:1 - < deploy/builders/node-go.Dockerfile
```

Em **Execuções**, a seção **GitHub Actions** lista workflows do mesmo commit
nos espelhos GitHub e permite abrir os jobs de uma tentativa. Espelhos privados
precisam de um token com leitura de Actions. O painel do build reaproveitado
mostra o runner e leva à execução que produziu o artefato.

### Espelho para GitHub ou Bitbucket

```sh
ssh-keygen -t ed25519 -N '' -f key -C esteira-meu-repo   # chave de deploy com escrita, só deste repo
sudo -u esteira esteira admin secret-set meu-repo github_key < key && shred -u key
ssh-keyscan github.com bitbucket.org > kh   # compare com as impressões publicadas pelos forges
sudo -u esteira esteira admin known-hosts < kh
# token com "Commit statuses: write" neste repo (fine-grained PAT no GitHub,
# acrescente "Actions: read" para consultar workflows de um espelho privado;
# access token de repositório no Bitbucket; "usuario:api_token" também é aceito)
sudo -u esteira esteira admin secret-set meu-repo github_status < token
sudo -u esteira esteira admin mirror-set meu-repo github --kind github \
  --url git@github.com:owner/meu-repo.git --ssh-key github_key --status-token github_status
```

No forge, use o gate de [examples/github-gate.yml](examples/github-gate.yml) ou [examples/bitbucket-gate.yml](examples/bitbucket-gate.yml): o job consulta o status `esteira/<job>` e encerra em segundos quando o build já existe. Num repo que só passa pela Esteira, o `on: push` do forge pode simplesmente sair.

## API (tailnet, token de dono)

| Rota | Uso |
|---|---|
| `GET /healthz`, `GET /.well-known/suite-service.json`, `/v1/pair/*` | kit da Suite |
| `GET\|POST /git/<repo>.git/...` | smart HTTP (`git push`/`fetch`), autenticado por Basic com o token |
| `GET /v1/repos/{repo}/attestations/{build\|deploy}/{nome}/{tree}` | 200 com o run, ou 404 |
| `POST /v1/repos/{repo}/runs` | reporta um run feito fora (Mac): `running` no início, depois o resultado com o `id` devolvido |
| `PUT\|GET /v1/blobs/{sha256}` | artefatos (verificados por hash) |
| `GET /v1/pipelines`, `/v1/pipelines/{id}`, `POST .../rerun`, `.../cancel` | pipelines (runs com steps); `rerun` devolve `pipelineId`, `cancel` devolve `{canceled, status, cancelRequested}` |
| `GET /v1/runs/{id}`, `/v1/runs/{id}/log?offset=&limit=`, `POST .../cancel` | run, log por faixa (um step = offset/length) |
| `GET /v1/repos/{repo}/refs`, `/recipe?ref=`, `POST /dispatch` | refs, receita, execução manual (devolve `pipelineId`) |
| `GET /v1/runners`, `/v1/stats?days=`, `/v1/config`, `/v1/me` | runners, insights, configuração (com a última limpeza em `gc`) |
| `POST /v1/gc` | roda a limpeza de disco agora |
| `PUT\|DELETE /v1/repos/{repo}/mirrors/{name}`, `POST /v1/repos`, `DELETE /v1/devices/{id}` | configuração pelos clientes |
| `GET /dl/{sha256}/{arquivo}`, `/git/homebrew-tap.git` | Homebrew (token ou login da tailnet permitido) |

## Capturas de tela da documentação

`scripts/capture-docs.mjs` sobe o servidor real com dados fictícios (`scripts/docs-demo`, diretório temporário e porta livre) e salva os PNGs em `docs/screenshots/`.
Rode com `PLAYWRIGHT_CORE=<node_modules/playwright-core> CHROMIUM_PATH=<Chromium> node scripts/capture-docs.mjs [nome ...]` (precisa de Go e Node).

## Testes

```sh
go test -race ./...
```

O teste ponta a ponta (`internal/api/e2e_test.go`) faz um `git push` real por HTTP, chunked como num push grande, e confere três coisas: um único build com artefato; reuso em commit vazio, tag e deploy; e novo build quando o tree muda. No Linux esse caminho roda em container e é validado no homelab.
