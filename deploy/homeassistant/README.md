# runscaler com o Home Assistant

Este fork deixa o Home Assistant ver e mudar o runscaler. A integração do HA fica em outro repositório: `PatrikGuerra/ha-runscaler`.

## Como as partes se falam

```text
Home Assistant (network_mode: host)
  ├── GET  http://127.0.0.1:8089/healthz           → estado
  ├── lê   /runscaler-exchange/outbox/*.json       → config atual, resultado do pedido
  ├── lê   /runscaler-exchange/logs/runner.log     → log
  └── grava /runscaler-exchange/inbox/request.json → pedido
runscaler (este fork): internal/inbox valida o pedido → aplica → drain → reinicia
```

O `internal/inbox` aceita só uma lista fechada de campos. Um pedido não consegue ligar o `dind`, trocar a rede nem montar volumes. O contrato JSON está em `internal/inbox/testdata/contract/`.

Com `min-runners = "auto"`, o painel mostra 0 e preserva o modo automático ao salvar outros campos. Escolher 1 fixa um runner em espera. Para voltar ao modo automático ou fixar 0, edite o `config.toml` e reinicie o serviço.

## Instalar no host

Prepare primeiro o [Docker exclusivo para os runners](isolamento.md). O Compose exige o GID do socket em `/opt/runscaler/.env`. A integração usa a porta de saúde e os arquivos mesmo com a API opcional desligada.

1. Crie a pasta de troca. Os dois lados rodam como uid 0, então `root` é o dono:

   ```bash
   sudo install -d -o root -g root -m 0700 \
     /opt/runscaler/exchange /opt/runscaler/exchange/inbox \
     /opt/runscaler/exchange/outbox /opt/runscaler/exchange/logs
   ```

2. Em `/opt/runscaler/data/config.toml`, ajuste os campos existentes. Declare as chaves globais antes das tabelas TOML e preserve os campos de cada grupo.

   ```toml
   log-file = "/var/log/runner/runner.log"   # root only logs under /var/log; compose maps it to exchange/logs
   health-address = "0.0.0.0"   # inside the container; compose publishes it only on 127.0.0.1
   health-port = 8089

   # Ajuste a tabela [docker] existente para cada grupo.
   [docker]
   socket = "/runner-engine/docker.sock"
   daemon-mode = "none"
   dind = false
   network = "runners"
   shared-volume = ""
   ```

3. Copie o `compose.yaml` desta pasta para `/opt/runscaler/compose.yaml` e suba:

   ```bash
   cd /opt/runscaler
   sudo docker compose config --quiet
   sudo docker compose pull
   sudo docker compose up -d --no-deps runscaler
   curl -s http://127.0.0.1:8089/healthz
   ```

4. No compose do Home Assistant, acrescente o volume e recrie o container:

   ```yaml
       volumes:
         - /opt/runscaler/exchange:/runscaler-exchange
   ```

## Conferir o isolamento

Com o gerenciador ativo, execute `sudo ./verificar-isolamento.sh` no host a partir desta pasta. A verificação compara os dois serviços e os caminhos de montagem. Os testes de rede e de carga aparecem em [isolamento.md](isolamento.md).

## Se uma config nova não subir

O `inbox` guarda a config anterior em `config.toml.bak`:

```bash
sudo cp /opt/runscaler/data/config.toml.bak /opt/runscaler/data/config.toml
sudo docker compose restart runscaler
```

## Imagem

O workflow `.github/workflows/images.yml` publica `ghcr.io/patrikguerra/runscaler:<tag>` (arm64 e amd64) quando uma tag `v*-ha.*` é enviada. O `Dockerfile` compila na máquina de build e termina em `scratch`, então o arm64 sai sem emulação.
