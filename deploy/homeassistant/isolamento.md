# Docker exclusivo para os runners no Orange Pi

O Docker principal inicia o Home Assistant e o gerenciador. O gerenciador recebe apenas o socket do serviço Docker rootless usado pelos runners. Qualquer processo com acesso a esse socket controla todos os recursos do serviço dedicado. Reserve a instância para um único gerenciador e repositórios confiáveis. Os dois serviços usam o mesmo kernel, disco e memória física.

## Pré-requisitos

1. Prepare uma conta dedicada com UID e GID livres, sem senha interativa, sem sudo, sem grupo docker e sem acesso ao socket principal. Confira as faixas em `/etc/subuid` e `/etc/subgid`. Bloqueie a leitura das pastas do HA, dados do gerenciador e chaves pela conta. Um daemon rootless consegue montar arquivos legíveis por seu usuário.
2. Siga as [instruções de Docker rootless](https://docs.docker.com/engine/security/rootless/) mantendo o Docker principal ativo. Verifique systemd de usuário, linger, cgroup v2 e delegação de CPU, memória e processos. No Pi de 2 GB, a unidade do usuário recebeu 150% de CPU, 640 MiB de memória preferencial, limite de 800 MiB, 128 MiB de swap e 448 processos. Verifique os limites efetivos e o espaço livre antes de aceitar jobs.
3. Restrinja a saída da conta dedicada antes de iniciar o segundo serviço. No Pi, a unidade de usuário depende de um filtro nftables que identifica o UID do processo de rede rootless. Bloqueie endereços locais, LAN, redes privadas, rotas de administração e IPv6 quando sem política equivalente. Autorize DNS apenas para os resolvedores escolhidos e HTTPS público. Confira os contadores do filtro durante o teste. As regras de bridge do Docker principal não bastam para slirp4netns.
4. Crie a pasta `/opt/runscaler/runner-engine` com modo 0710 e dono e grupo da conta dedicada. Os diretórios superiores precisam permitir travessia. Configure o serviço de usuário para usar `dockerd-rootless.sh --host=unix:///opt/runscaler/runner-engine/docker.sock --group=root` com slirp4netns, acesso ao loopback do host bloqueado, publicação de portas desativada e DNS autorizado. No modo rootless, o grupo root interno é mapeado para o GID primário dessa conta no host.
5. Verifique que o socket existe, tem modo 0660 e pertence ao usuário e grupo dedicados. Em `/opt/runscaler/.env`, defina `RUNNER_ENGINE_GID` com o GID numérico mostrado por `stat -c %g /opt/runscaler/runner-engine/docker.sock`. Preserve as demais variáveis do arquivo. O Compose monta o diretório em modo de leitura para acompanhar a recriação do socket. As permissões do socket ainda permitem enviar comandos ao Docker dedicado.

### Configuração de referência do serviço de usuário

Para uma conta `rsjobs` sem login interativo, execute as operações administrativas de systemd com `systemctl --user -M rsjobs@.host` a partir de uma sessão administrativa. Confira a delegação de controles e a proteção de rede antes de ativar o serviço. Este trecho mostra os parâmetros relevantes da unidade de usuário. Substitua os resolvedores de exemplo pelos IPs autorizados no filtro de saída.

```ini
[Service]
Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_NET=slirp4netns
Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_DISABLE_HOST_LOOPBACK=true
Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_PORT_DRIVER=none
ExecStart=
ExecStart=/usr/bin/dockerd-rootless.sh --host=unix:///opt/runscaler/runner-engine/docker.sock --group=root --dns=DNS_PRIMARIO --dns=DNS_SECUNDARIO --log-opt max-size=5m --log-opt max-file=2
```

No host, o diretório de trabalho do HA fica protegido por uma ACL que bloqueia a conta dedicada. Confira as permissões novamente após restaurar backups, inclusive de diretórios pais. Teste com `sudo -u rsjobs test ! -r /opt/homeassistant/config/secrets.yaml`. Para o teste de acesso do HA, confira também a leitura da configuração pelo usuário que executa o serviço.

O filtro de rede deve existir antes da inicialização do usuário. A implantação no Pi usa uma tabela inet separada com chain de saída por UID, encerrada por rejeição, e a unidade de usuário depende do serviço de filtro. O limite de memória da conta cobre o daemon e todos os contêineres. Os recursos do gerenciador entram na conta do Docker principal.

## Preparar antes da troca

Use o cliente do host com destino explícito em todas as operações do segundo Docker. Os comandos abaixo pressupõem acesso administrativo no host e o nome de rede usado no exemplo. Crie a rede uma única vez.

```sh
engine=unix:///opt/runscaler/runner-engine/docker.sock
docker -H "$engine" info --format '{{.ID}} {{.SecurityOptions}} {{.CgroupDriver}}'
docker -H "$engine" network create --driver bridge -o com.docker.network.bridge.enable_icc=false runners
```

Faça cópias privadas da configuração do gerenciador e do Compose antes da troca. Aguarde capacidade em uso igual a zero, fila vazia e nenhum pedido de arquivo pendente. Aplique a tabela Docker do [guia de instalação](README.md) em cada grupo e use uma única vaga inicialmente. No Pi a primeira validação usou um núcleo, 448 MiB e 128 processos por job. Confirme que a carga real cabe nesse orçamento.

```sh
cd /opt/runscaler
docker compose config --quiet
docker compose run --rm --no-deps --entrypoint runner runscaler validate --config /data/config.toml --preflight
docker compose up -d --no-deps runscaler
docker exec runscaler runner validate --config /data/config.toml --preflight
curl -fsS http://127.0.0.1:8089/readyz
```

## Aceite e recuperação

- Compare os IDs dos dois daemons. Confira as montagens do gerenciador. O único acesso ao Docker deve ser `/runner-engine/docker.sock`. A consulta pelo ID de um contêiner do Docker principal deve falhar no segundo serviço.
- Em um job efêmero, confirme acesso ao GitHub, bloqueio de HA, SSH e roteador e ausência dos sockets, diretórios de troca e credenciais do gerenciador. Observe memória, processos, espaço livre, tempo de resposta do HA e limpeza após término e cancelamento.
- Teste a recriação do socket em janela de manutenção. Confira o reinício das unidades de usuário, as regras de rede e a montagem do gerenciador antes de liberar jobs. Um erro de isolamento exige suspender o recebimento de jobs e corrigir o serviço dedicado. Preserve o Docker principal e os dados do HA.
- Para reverter uma atualização da imagem, mantenha o socket exclusivo e o GID. Restaure apenas a imagem e a configuração compatíveis com o isolamento. O HA conserva a troca por arquivos e a consulta a `/healthz`. A API de gestão é opcional.

Consulte [limites no Docker rootless](https://docs.docker.com/engine/security/rootless/tips/) e [proteção de runners próprios](https://docs.github.com/en/actions/reference/security/secure-use).
