# PLAN: Leitor de Logs Remoto via SSH Exec (Linux)

## Visão Geral

Implementar suporte no `mcp-core` para que a ferramenta genérica `analyze_log_file` consiga extrair as linhas de um log localizadas em máquinas virtuais/servidores remotas de Linux (`Tenant`).
Para alta performance e menor consumo de banda/RAM, não realizaremos download SFTP do arquivo inteiro. Ao invés disso, utilizaremos **SSH Exec** executando comandos nativos do Unix (ex: `tail` e `grep`) para colher as amostras exatas via rede.

## Tipo de Projeto
**BACKEND** (Golang) / Categoria: Rede e Infraestrutura

## Decisões Arquiteturais
- **Protocolo**: SSH (`golang.org/x/crypto/ssh`). Não usaremos SFTP nem leituras cruéis de rede.
- **Estratégia**: Executar comando remoto, capturar STDOUT/STDERR, delegando as validações de limites (MaxLines, filtros) ao OS do Linux-side.
- **Interface Mântida**: Continuaremos usando `logreader.LogReader` perfeitamente, garantindo que o `LogParser` final não saiba a diferença de onde a string crua e as contagens vieram.
- **Autenticação Dinâmica**: A chave criptográfica RSA/PEM da máquina virtual alvo trafega em trânsito via resposta segura em memória do `auth-api` para a rotina específica da ferramenta.
- **Resolução de Wildcard**: Scripts in-line simples como `ls -1t [path] | head -n 1` na remote thread resolverão pathing sem estressar a ponte MCP.

## Estrutura de Arquivos Adicionais

```
mcp-core/
├── internal/
│   ├── infrastructure/
│   │   ├── logreader/
│   │   │   ├── ssh_reader.go         # 🆕 Implementação de LogReader remoto via x/crypto/ssh
│   │   │   └── ssh_factory.go        # 🆕 Fábrica para gerenciar certificados Client de SSH
│   └── tools/
│       └── log_analyzer.go           # 🔄 Ajustado para decidir Contexto Local vs SSH
```

---

## Tarefas (Task Breakdown)

### Fase 1: Componente SSH e Conexão Segura

#### TASK-1.1: Tratar Conexões SSH (Setup)
- **Agent:** `backend-specialist`
- **Prioridade:** P0
- **OUTPUT →** Em `internal/infrastructure/logreader/ssh_client.go`
  - Criar pacote dependência `golang.org/x/crypto/ssh` (`go get ...`).
  - Funções para processar `signer` através do string literal PEM fornecida no Payload da API de auto.

#### TASK-1.2: Implementar a classe `SSHLogReader`
- **Agent:** `backend-specialist`
- **Prioridade:** P0
- **OUTPUT →** Em `internal/infrastructure/logreader/ssh_reader.go`
  - Respeitar a assinatura `Read(ctx, path string, opts ReadOptions)`.
  - Regra de Bash Builder para performance na request Exec:
    - Se tem wildcard (Ex: `/opt/logs/*.txt`) -> Usar encadeamento ou xargs para bater apenas no mais recente via `ls -t`.
    - Transmitir a Option `FilterLevel` como um param de `grep -i`.
    - Executar limite `TailMode` + `MaxLines` num final `tail -n X`.
  - Capturar StdOut e quebrar em array limitando max size nativamente pela string gerada. Devolver p/ o Content e prosseguir via `LogParser` original (este último que empacotará stacktraces Java, infos, etc).

---

### Fase 2: Adaptação e Roteamento na Tool MCP

#### TASK-2.1: Dinâmismo de Roteamento em `log_analyzer.go`
- **Agent:** `backend-specialist`
- **Prioridade:** P1
- **OUTPUT →** Em `internal/tools/log_analyzer.go`
  - Durante o método `Execute()`, obter no payload do auth-api o Config gerido.
  - O JSON agora pode revelar um Type Server (Ex: `{"kind": "ssh", "host": "10...:22", "user": "ec2-user", "private_key": "-----BEGIN RSA...", "log_path": "/var/log/*.txt" }`).
  - Lógica Factory: Manteve nula a sub-config SSH -> Injeta e segue pela thread do `LocalLogReader`. Veio propriedades de SSH -> injeta via `NewSSHLogReader(config)`.

#### TASK-2.2: Proteção de Shell Command (Security RCE)
- **Agent:** `security-auditor` em conjunto com backend
- **Prioridade:** P2
- **OUTPUT →** Função embutida validando injetores destrutivos tipo `&& rm -rf /` que o operador LLM eventualmente tente forçar na string em Path / Filter. Limpeza forte escapando Strings do Path e do Grep.

---

## ✅ FASE X: VERIFICAÇÃO FINAL

- [ ] Dependência: `golang.org/x/crypto/...` adicionado semanticamente.
- [ ] Segurança: Escaping blindando a concatenação enviada p/ bash da sessão remote.
- [ ] Integração: O `LogParser.Parse()` original conseguiu devorar a amostra extraída sem quebrar as Expressões de Data e Stacktrace.
- [ ] Tipagem e Build testados e aptos sem alertas `go vet ./...`
