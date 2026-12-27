# Runscaler: guia do fork em português

Este [fork](https://github.com/PatrikGuerra/runscaler) acrescenta ao [RunScaler original](https://github.com/ysya/runscaler) três recursos para quem roda o Home Assistant (HA) e runners do GitHub Actions na mesma máquina. O HA pode enviar pedidos por arquivos, o gerenciador pode usar um Docker exclusivo e outros clientes podem consultar uma API local de leitura.

| Quero… | Recurso | O que preciso ativar |
| --- | --- | --- |
| Acompanhar a fila, a capacidade e as falhas no HA | O plugin lê `/healthz`, que já existe no original. | Porta de saúde acessível pelo HA e [integração do HA](https://github.com/PatrikGuerra/ha-runscaler). |
| Ajustar limites ou reiniciar pelo painel | O fork recebe e valida pedidos por arquivo. | `RUNNER_EXCHANGE_DIR` e pasta de troca compartilhada. |
| Proteger os contêineres do HA e de outros serviços | O Compose do fork direciona o gerenciador ao Docker dedicado aos runners. | Segundo serviço Docker, usuário exclusivo, socket e rede próprios. |
| Consultar a configuração em execução com outro cliente | A API v1 expõe a configuração pública, a revisão e o estado dos grupos. | Binário com a API e `RUNNER_API_SOCKET` em uma pasta privada. |

## Como o Home Assistant controla o RunScaler

A integração do HA fica em [ha-runscaler](https://github.com/PatrikGuerra/ha-runscaler). Ela usa uma consulta periódica a `/healthz` e uma pasta compartilhada. Os sensores, os comandos, a edição e os logs continuam funcionando com a API de gestão desligada. Os dois canais podem operar ao mesmo tempo, sem migração de arquivos.

Exemplo: ao ajustar a memória no painel, o HA guarda um rascunho. Quando você aplica a mudança, o painel grava `inbox/request.json`. O RunScaler verifica os campos permitidos, valida o TOML provisório e guarda o anterior em `config.toml.bak`. Se aceitar o pedido, grava o resultado e inicia a drenagem. Durante a drenagem, o gerenciador aguarda os jobs em curso até o prazo configurado. Quando o processo termina, o Compose reinicia o serviço.

| Caminho dentro da pasta de troca | Uso |
| --- | --- |
| `inbox/request.json` | Um pedido por vez. O painel pode pedir aplicação de configuração, reinício ou parada imediata. |
| `outbox/current-config.json` | Configuração editável e informações de leitura do painel. |
| `outbox/result.json` | Resultado do último pedido, identificado pelo mesmo ID da solicitação. |
| `logs/runner.log` | Log compartilhado com o painel pelo volume de logs do Compose. |

**Como confirmar uma alteração.** O resultado positivo confirma que o gerenciador aplicou o pedido. Ele publica esse resultado antes de reiniciar. Aguarde `/readyz` responder com sucesso e confira a configuração carregada. A parada imediata pode interromper jobs. Com `restart: unless-stopped`, o Compose pode iniciar o serviço novamente.

O painel edita configurações de grupo único. Entre os campos permitidos estão os limites de runners, CPU, memória, imagem, nível de log e tempo de drenagem. O socket, a rede e os volumes ficam fora da [lista de campos editáveis](internal/inbox/fields.go). Quando `min-runners = "auto"`, o painel mostra zero e preserva o modo automático ao salvar outros ajustes.

**Permissões da pasta.** Quem grava na caixa de entrada pode solicitar ações administrativas. O gerenciador também aceita pedidos de troca da chave do GitHub App pelo protocolo de arquivos. Restrinja a escrita aos clientes autorizados. Mantenha essa pasta e as credenciais fora dos jobs.

[Instalação com o Home Assistant e restauração do TOML](deploy/homeassistant/README.md) · [Exemplos de pedidos JSON usados nos testes](internal/inbox/testdata/contract/)

## O que o segundo Docker isola

O original já aceita selecionar um socket Docker. O fork fornece o [Compose](deploy/homeassistant/compose.yaml), o [roteiro de isolamento](deploy/homeassistant/isolamento.md) e o [script de verificação](deploy/homeassistant/verificar-isolamento.sh).

- **Docker principal:** executa o Home Assistant, o gerenciador RunScaler e os outros serviços do host.
- **Docker exclusivo:** executa os runners temporários e seus auxiliares em modo rootless, com usuário dedicado. O gerenciador recebe apenas a pasta do socket dessa instância.
- **Jobs:** com `daemon-mode = "none"`, executam sem socket Docker. O gerenciamento continua funcionando pelo socket exclusivo montado em `/runner-engine/docker.sock`.

O gerenciador controla toda a instância dedicada. Reserve-a para os runners. O modo rootless reduz privilégios, mas os dois ambientes ainda compartilham kernel, memória e disco. Defina limites de recursos e teste o bloqueio da rede local a partir de um job.

## Quando usar a API local

Use a API para descobrir o que o binário suporta ou consultar a configuração efetiva sem ler o TOML. A v1 aceita `GET` e `HEAD` por socket Unix. A variável `RUNNER_API_SOCKET` define o caminho absoluto. Sem essa variável, a API fica desligada. A pasta deve pertencer ao usuário do gerenciador com modo `0700`. O socket usa `0600`.

| Consulta | Resposta |
| --- | --- |
| `GET /api/v1/capabilities` | Versão do contrato, recursos disponíveis e indicação de somente leitura. |
| `GET /api/v1/status` | Estado de todos os grupos, capacidade, métricas e, quando disponíveis, disco e cache. |
| `GET /api/v1/config` | Configuração pública em uso, limites efetivos e revisão. Credenciais e caminhos privados ficam de fora. |

Para consultar a configuração somente quando ela mudar, compare `config_revision` do estado com `revision` da última configuração lida. A revisão cobre apenas os campos públicos carregados pelo processo. O HA continua enviando comandos por arquivos.

[Ativação, exemplos de consulta e contrato da API](docs/management-api.md)

## Qual versão contém cada recurso?

O [Compose de referência](deploy/homeassistant/compose.yaml) usa a [imagem `v0.23.0-ha.4`](https://github.com/PatrikGuerra/runscaler/actions/runs/52149683652) para Linux ARM64 e AMD64. A imagem inclui a API de leitura, que fica desligada por padrão. O [guia de instalação](deploy/homeassistant/README.md) mostra como ativar o socket privado mantendo a integração do HA por arquivos.

A imagem `v0.23.0-ha.3` também aceita pedidos por arquivos e antecede a API. Nas duas versões, o isolamento dos runners depende do serviço Docker dedicado e da montagem do socket no host.

O [workflow de imagens do fork](.github/workflows/images.yml) publica para Linux ARM64 e AMD64 ao receber uma tag `v*-ha.*`. O Compose mantém essa versão até você trocar a tag e recriar o contêiner.

## Os nove commits que formaram o fork

A comparação abaixo usa a [base original `cab1c99`](https://github.com/ysya/runscaler/commit/cab1c99) e a [consolidação `6f2e123`](https://github.com/PatrikGuerra/runscaler/commit/6f2e123). Nesse ponto, o fork continha todos os commits da base e mais nove. Sete trouxeram mudanças diretas e dois integraram históricos. O comparativo inclui 25 arquivos, com 1.943 linhas adicionadas e 9 removidas. O guia e as alterações posteriores ficam fora dessa contagem.

| Commit | O que mudou |
| --- | --- |
| [`724881f`](https://github.com/PatrikGuerra/runscaler/commit/724881f) | Criou a caixa de entrada, a validação e o processamento de configurações, chaves e comandos. |
| [`5b7ea8b`](https://github.com/PatrikGuerra/runscaler/commit/5b7ea8b) | Acrescentou o Compose do HA, os exemplos JSON e a imagem mínima em `scratch` para ARM64 e AMD64. |
| [`b0e57a2`](https://github.com/PatrikGuerra/runscaler/commit/b0e57a2) | Corrigiu a validação do arquivo temporário. O nome `config.new.toml` mantém a extensão TOML. |
| [`f7cd72f`](https://github.com/PatrikGuerra/runscaler/commit/f7cd72f) | Fixou a imagem do Compose em `v0.23.0-ha.3` para tornar a instalação reproduzível. |
| [`c2f57d4`](https://github.com/PatrikGuerra/runscaler/commit/c2f57d4) | Ajustou o caminho do log para `/var/log/runner` e a montagem compartilhada com o HA. |
| [`6c98dbf`](https://github.com/PatrikGuerra/runscaler/commit/6c98dbf) | Integrou 26 commits do original. Compatibilizou a compilação e preservou o mínimo automático ao salvar pelo painel. |
| [`d46af2c`](https://github.com/PatrikGuerra/runscaler/commit/d46af2c) | Adicionou a API v1 opcional de leitura e testes do contrato e do socket. |
| [`31a1b1d`](https://github.com/PatrikGuerra/runscaler/commit/31a1b1d) | Trocou a montagem do Docker principal pela pasta do socket exclusivo e acrescentou o guia e a verificação de isolamento. |
| [`6f2e123`](https://github.com/PatrikGuerra/runscaler/commit/6f2e123) | Reuniu a API, a integração do HA e a implantação isolada na `main`. |

Para conferir esse recorte em um clone do fork:

```bash
git log --reverse --date-order --oneline cab1c99..6f2e123
git diff --stat cab1c99 6f2e123
```

Para as funções gerais de escalonamento, consulte o [README principal](README.md). Este fork segue a [licença do projeto](LICENSE).
