import { existsSync, readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

const SEVERITY_RANK = Object.freeze({
  CRITICAL: 3,
  HIGH: 2,
  MEDIUM: 1,
  LOW: 0,
  UNKNOWN: -1,
});

const ACTIONABLE_SEVERITIES = new Set(['MEDIUM', 'HIGH', 'CRITICAL']);

const SEVERITY_PT_BR = Object.freeze({
  CRITICAL: {
    label: 'CRÍTICA',
    meaning:
      'Representa um risco imediato e severo à aplicação. Pode permitir execução remota de código, bypass de autenticação ou exposição massiva de dados sem pré-requisitos complexos. A correção deve ser priorizada imediatamente.',
  },
  HIGH: {
    label: 'ALTA',
    meaning:
      'Representa um risco significativo à segurança, podendo resultar em escalonamento de privilégios, acesso não autorizado a dados sensíveis ou negação de serviço (DoS). Recomenda-se correção prioritária.',
  },
  MEDIUM: {
    label: 'MODERADA',
    meaning:
      'Representa um risco moderado, geralmente exigindo condições específicas ou interação prévia para exploração. Deve ser planejada e corrigida para reduzir a superfície de ataque da aplicação.',
  },
});

const REQUIRED_LABELS = Object.freeze([
  { name: 'security', color: 'd73a4a', description: 'Alerta de segurança automatizado' },
  { name: 'vulnerability', color: 'fbca04', description: 'Vulnerabilidade identificada em análise estática/imagem' },
  { name: 'severity:medium', color: 'fbca04', description: 'Vulnerabilidade de severidade moderada (MEDIUM)' },
  { name: 'severity:high', color: 'd93f0b', description: 'Vulnerabilidade de severidade alta (HIGH)' },
  { name: 'severity:critical', color: 'b60205', description: 'Vulnerabilidade de severidade crítica (CRITICAL)' },
]);

const GITHUB_API_VERSION = '2022-11-28';
const GITHUB_API_BASE = 'https://api.github.com';
const MAX_TITLE_LENGTH = 200;
const MAX_DESCRIPTION_LENGTH = 4000;
const MAX_ISSUE_PAGES = 50;
const REPOSITORY_PATTERN = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/;

export function normalizeSeverity(raw) {
  if (typeof raw !== 'string') return 'UNKNOWN';
  const upper = raw.trim().toUpperCase();
  if (upper === 'MODERATE') return 'MEDIUM';
  if (upper in SEVERITY_RANK) return upper;
  return 'UNKNOWN';
}

export function isActionableSeverity(severity) {
  return ACTIONABLE_SEVERITIES.has(normalizeSeverity(severity));
}

function sanitizeSingleLine(value) {
  if (typeof value !== 'string') return '';
  return value.replace(/[\r\n\t]+/g, ' ').replace(/\s{2,}/g, ' ').trim();
}

function sanitizeTableCell(value) {
  const line = sanitizeSingleLine(value);
  return line ? line.replace(/\|/g, '\\|') : 'N/A';
}

function isSafeHttpUrl(url) {
  if (typeof url !== 'string') return false;
  try {
    const parsed = new URL(url.trim());
    return parsed.protocol === 'https:' || parsed.protocol === 'http:';
  } catch {
    return false;
  }
}

function uniqueStrings(values) {
  const seen = new Set();
  const result = [];
  for (const raw of values) {
    if (typeof raw !== 'string') continue;
    const trimmed = raw.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    result.push(trimmed);
  }
  return result;
}

function extractTrivyCvssScore(cvssMap) {
  if (!cvssMap || typeof cvssMap !== 'object') return null;
  let best = null;
  for (const entry of Object.values(cvssMap)) {
    if (!entry || typeof entry !== 'object') continue;
    const candidate = entry.V3Score ?? entry.V2Score ?? entry.Score;
    if (typeof candidate === 'number' && Number.isFinite(candidate)) {
      if (best === null || candidate > best) best = candidate;
    }
  }
  return best;
}

export function parseTrivyJson(data, sourceLabel = 'trivy') {
  if (!data || typeof data !== 'object' || !Array.isArray(data.Results)) {
    return [];
  }

  const findings = [];
  for (const result of data.Results) {
    if (!result || !Array.isArray(result.Vulnerabilities)) continue;
    const target = typeof result.Target === 'string' ? result.Target.trim() : '';

    for (const vuln of result.Vulnerabilities) {
      if (!vuln || typeof vuln.VulnerabilityID !== 'string') continue;
      const id = vuln.VulnerabilityID.trim();
      if (!id) continue;

      const refs = uniqueStrings([
        vuln.PrimaryURL,
        ...(Array.isArray(vuln.References) ? vuln.References : []),
      ]).filter(isSafeHttpUrl);

      findings.push({
        id,
        title: typeof vuln.Title === 'string' && vuln.Title.trim() ? vuln.Title.trim() : id,
        description: typeof vuln.Description === 'string' ? vuln.Description.trim() : '',
        severity: normalizeSeverity(vuln.Severity),
        pkgName: typeof vuln.PkgName === 'string' ? vuln.PkgName.trim() : '',
        installedVersion: typeof vuln.InstalledVersion === 'string' ? vuln.InstalledVersion.trim() : '',
        fixedVersion: typeof vuln.FixedVersion === 'string' ? vuln.FixedVersion.trim() : '',
        target,
        source: sourceLabel,
        references: refs,
        cvssScore: extractTrivyCvssScore(vuln.CVSS),
      });
    }
  }
  return findings;
}

function parseJsonStream(text) {
  const objects = [];
  const trimmed = text.trim();
  if (!trimmed) return objects;

  const lines = trimmed.split(/\r?\n/);
  let allLinesParsed = true;
  for (const line of lines) {
    const clean = line.trim();
    if (!clean) continue;
    try {
      objects.push(JSON.parse(clean));
    } catch {
      allLinesParsed = false;
      break;
    }
  }
  if (allLinesParsed) return objects;

  // Fallback for multi-line concatenated JSON objects emitted by govulncheck -json
  objects.length = 0;
  let depth = 0;
  let start = -1;
  let inString = false;
  let escapeNext = false;

  for (let i = 0; i < trimmed.length; i += 1) {
    const ch = trimmed[i];
    if (inString) {
      if (escapeNext) {
        escapeNext = false;
      } else if (ch === '\\') {
        escapeNext = true;
      } else if (ch === '"') {
        inString = false;
      }
      continue;
    }

    if (ch === '"') {
      inString = true;
    } else if (ch === '{') {
      if (depth === 0) start = i;
      depth += 1;
    } else if (ch === '}' && depth > 0) {
      depth -= 1;
      if (depth === 0 && start !== -1) {
        const chunk = trimmed.slice(start, i + 1);
        start = -1;
        try {
          objects.push(JSON.parse(chunk));
        } catch {
          // Skip malformed object and continue parsing remaining stream
        }
      }
    }
  }
  return objects;
}

function severityFromCvssScore(score) {
  if (typeof score !== 'number' || !Number.isFinite(score) || score <= 0) return 'UNKNOWN';
  if (score >= 9.0) return 'CRITICAL';
  if (score >= 7.0) return 'HIGH';
  if (score >= 4.0) return 'MEDIUM';
  return 'LOW';
}

function extractOsvSeverity(osv, hasReachableTrace) {
  let cvssScore = null;
  let severity = normalizeSeverity(osv?.database_specific?.severity);

  if (severity === 'UNKNOWN' && Array.isArray(osv?.affected)) {
    for (const affected of osv.affected) {
      const candidate = normalizeSeverity(affected?.database_specific?.severity);
      if (candidate !== 'UNKNOWN') {
        severity = candidate;
        break;
      }
    }
  }

  if (Array.isArray(osv?.severity)) {
    for (const entry of osv.severity) {
      const numeric = typeof entry?.score === 'number' ? entry.score : Number(entry?.score);
      if (Number.isFinite(numeric) && (cvssScore === null || numeric > cvssScore)) {
        cvssScore = numeric;
      }
    }
    if (severity === 'UNKNOWN' && cvssScore !== null) {
      severity = severityFromCvssScore(cvssScore);
    }
  }

  if (severity === 'UNKNOWN') {
    severity = hasReachableTrace ? 'HIGH' : 'MEDIUM';
  }

  return { severity, cvssScore };
}

function extractOsvFixedVersion(osv, moduleName) {
  if (!Array.isArray(osv?.affected)) return '';
  let fallback = '';

  for (const affected of osv.affected) {
    const matchesModule =
      moduleName &&
      (affected?.module?.path === moduleName || affected?.package?.name === moduleName);
    const ranges = Array.isArray(affected?.ranges) ? affected.ranges : [];

    for (const range of ranges) {
      const events = Array.isArray(range?.events) ? range.events : [];
      for (const event of events) {
        if (typeof event?.fixed === 'string' && event.fixed.trim()) {
          const fixed = event.fixed.trim();
          if (matchesModule) return fixed;
          if (!fallback) fallback = fixed;
        }
      }
    }
  }
  return fallback;
}

export function parseGovulncheckNdjson(ndjsonText) {
  if (typeof ndjsonText !== 'string' || !ndjsonText.trim()) {
    return [];
  }

  const events = parseJsonStream(ndjsonText);
  const osvById = new Map();
  const findings = [];

  for (const event of events) {
    if (event?.osv && typeof event.osv.id === 'string' && event.osv.id.trim()) {
      osvById.set(event.osv.id.trim(), event.osv);
    }
  }

  for (const event of events) {
    const finding = event?.finding;
    if (!finding || typeof finding.osv !== 'string' || !finding.osv.trim()) continue;

    const id = finding.osv.trim();
    const osv = osvById.get(id) ?? {};
    const trace = Array.isArray(finding.trace) ? finding.trace : [];
    const primaryTrace =
      trace.find((entry) => entry?.module && entry?.package) ??
      trace.find((entry) => entry?.module || entry?.package) ??
      {};
    const hasReachableTrace =
      trace.length > 0 && trace.some((entry) => typeof entry?.function === 'string' && entry.function.trim());

    const moduleName = typeof primaryTrace.module === 'string' ? primaryTrace.module.trim() : '';
    const pkgName =
      (typeof primaryTrace.package === 'string' && primaryTrace.package.trim()) ||
      moduleName ||
      osv?.affected?.[0]?.package?.name ||
      '';
    const installedVersion = typeof primaryTrace.version === 'string' ? primaryTrace.version.trim() : '';
    const fixedVersion =
      (typeof finding.fixed_version === 'string' && finding.fixed_version.trim()) ||
      extractOsvFixedVersion(osv, moduleName || pkgName);

    const { severity, cvssScore } = extractOsvSeverity(osv, hasReachableTrace);
    const references = uniqueStrings(
      Array.isArray(osv.references) ? osv.references.map((ref) => ref?.url) : []
    ).filter(isSafeHttpUrl);

    findings.push({
      id,
      title: typeof osv.summary === 'string' && osv.summary.trim() ? osv.summary.trim() : id,
      description:
        typeof osv.details === 'string' && osv.details.trim()
          ? osv.details.trim()
          : typeof osv.summary === 'string'
            ? osv.summary.trim()
            : '',
      severity,
      pkgName,
      installedVersion,
      fixedVersion,
      target: moduleName || pkgName || 'go-module',
      source: 'govulncheck',
      references,
      cvssScore,
    });
  }

  return findings;
}

export function mergeAndFilterFindings(allFindings) {
  if (!Array.isArray(allFindings)) return [];

  const merged = new Map();

  for (const raw of allFindings) {
    if (!raw || typeof raw.id !== 'string' || !raw.id.trim()) continue;
    const severity = normalizeSeverity(raw.severity);
    if (!isActionableSeverity(severity)) continue;

    const key = raw.id.trim().toUpperCase();
    const pkgName = typeof raw.pkgName === 'string' ? raw.pkgName.trim() : '';
    const installedVersion = typeof raw.installedVersion === 'string' ? raw.installedVersion.trim() : '';
    const fixedVersion = typeof raw.fixedVersion === 'string' ? raw.fixedVersion.trim() : '';
    const target = typeof raw.target === 'string' ? raw.target.trim() : '';
    const source = typeof raw.source === 'string' ? raw.source.trim() : '';
    const title = typeof raw.title === 'string' ? raw.title.trim() : '';
    const description = typeof raw.description === 'string' ? raw.description.trim() : '';
    const references = Array.isArray(raw.references) ? raw.references.filter(isSafeHttpUrl) : [];
    const cvssScore =
      typeof raw.cvssScore === 'number' && Number.isFinite(raw.cvssScore) ? raw.cvssScore : null;

    if (!merged.has(key)) {
      merged.set(key, {
        id: raw.id.trim(),
        title: title || raw.id.trim(),
        description,
        severity,
        pkgName,
        installedVersion,
        fixedVersion,
        sources: uniqueStrings([source]),
        targets: uniqueStrings([target]),
        packages: uniqueStrings([pkgName]),
        references: uniqueStrings(references),
        cvssScore,
      });
      continue;
    }

    const existing = merged.get(key);
    const isHigherSeverity = SEVERITY_RANK[severity] > SEVERITY_RANK[existing.severity];
    if (isHigherSeverity) {
      existing.severity = severity;
    }

    if (title && (existing.title === existing.id || (isHigherSeverity && title !== raw.id.trim()))) {
      existing.title = title;
    }
    if (description && (!existing.description || description.length > existing.description.length)) {
      existing.description = description;
    }
    if (fixedVersion && !existing.fixedVersion) {
      existing.fixedVersion = fixedVersion;
    }
    if (pkgName && !existing.pkgName) {
      existing.pkgName = pkgName;
    }
    if (installedVersion && !existing.installedVersion) {
      existing.installedVersion = installedVersion;
    }
    if (cvssScore !== null && (existing.cvssScore === null || cvssScore > existing.cvssScore)) {
      existing.cvssScore = cvssScore;
    }

    existing.sources = uniqueStrings([...existing.sources, source]);
    existing.targets = uniqueStrings([...existing.targets, target]);
    existing.packages = uniqueStrings([...existing.packages, pkgName]);
    existing.references = uniqueStrings([...existing.references, ...references]);
  }

  return Array.from(merged.values()).sort((a, b) => {
    const rankDiff = SEVERITY_RANK[b.severity] - SEVERITY_RANK[a.severity];
    if (rankDiff !== 0) return rankDiff;
    return a.id.localeCompare(b.id);
  });
}

export function buildIssueTitle(finding) {
  const severity = normalizeSeverity(finding?.severity);
  const id = sanitizeSingleLine(finding?.id || 'UNKNOWN-ID');
  const rawTitle = sanitizeSingleLine(finding?.title || id);
  const pkgName = sanitizeSingleLine(finding?.pkgName || '');

  const prefix = `[Security][${severity}] ${id}: `;
  const baseTitle = rawTitle === id ? `Vulnerabilidade detectada` : rawTitle;
  const pkgSuffix = pkgName && !baseTitle.includes(pkgName) ? ` (${pkgName})` : '';

  const fullWithPkg = `${prefix}${baseTitle}${pkgSuffix}`;
  if (fullWithPkg.length <= MAX_TITLE_LENGTH) {
    return fullWithPkg;
  }

  const fullWithoutPkg = `${prefix}${baseTitle}`;
  if (fullWithoutPkg.length <= MAX_TITLE_LENGTH) {
    return fullWithoutPkg;
  }

  const available = Math.max(10, MAX_TITLE_LENGTH - prefix.length - 3);
  return `${prefix}${baseTitle.slice(0, available).trimEnd()}...`;
}

function formatQuotedDescription(description) {
  const clean = typeof description === 'string' ? description.trim() : '';
  if (!clean) {
    return '> Descrição técnica detalhada não foi fornecida pelo scanner. Consulte as referências oficiais abaixo.';
  }
  const truncated =
    clean.length > MAX_DESCRIPTION_LENGTH
      ? `${clean.slice(0, MAX_DESCRIPTION_LENGTH).trimEnd()}\n\n[...descrição truncada]`
      : clean;
  return truncated
    .split(/\r?\n/)
    .map((line) => (line.trim() ? `> ${line}` : '>'))
    .join('\n');
}

export function buildIssueBody(finding, context = {}) {
  const severity = normalizeSeverity(finding?.severity);
  const severityInfo = SEVERITY_PT_BR[severity] ?? {
    label: severity,
    meaning: 'Vulnerabilidade de segurança identificada automaticamente pela esteira de CI/CD.',
  };

  const packages = uniqueStrings([
    ...(Array.isArray(finding?.packages) ? finding.packages : []),
    finding?.pkgName,
  ]);
  const sources = uniqueStrings([
    ...(Array.isArray(finding?.sources) ? finding.sources : []),
    finding?.source,
  ]);
  const targets = uniqueStrings([
    ...(Array.isArray(finding?.targets) ? finding.targets : []),
    finding?.target,
  ]);
  const references = uniqueStrings(Array.isArray(finding?.references) ? finding.references : []).filter(
    isSafeHttpUrl
  );

  const originAndTarget = [
    sources.length ? sources.join(', ') : null,
    targets.length ? targets.join(', ') : null,
  ]
    .filter(Boolean)
    .join(' — ');

  const cvssDisplay =
    typeof finding?.cvssScore === 'number' && Number.isFinite(finding.cvssScore)
      ? finding.cvssScore.toFixed(1)
      : 'N/A';

  const contextLines = [];
  if (context.branch) contextLines.push(`- **Branch:** \`${sanitizeSingleLine(context.branch)}\``);
  if (context.sha) contextLines.push(`- **Commit SHA:** \`${sanitizeSingleLine(context.sha)}\``);
  if (
    context.runId &&
    context.repository &&
    REPOSITORY_PATTERN.test(context.repository) &&
    /^\d+$/.test(String(context.runId))
  ) {
    const runUrl = `https://github.com/${context.repository}/actions/runs/${context.runId}`;
    contextLines.push(`- **Workflow Run:** [Execução #${context.runId}](${runUrl})`);
  }
  if (contextLines.length === 0) {
    contextLines.push('- Executado fora do contexto de um workflow GitHub Actions.');
  }

  const fixedVersion = sanitizeSingleLine(finding?.fixedVersion || '');
  const pkgDisplay = packages.length ? packages.map(sanitizeTableCell).join(', ') : 'N/A';
  const remediation = fixedVersion
    ? `Atualize o pacote afetado (\`${sanitizeSingleLine(packages[0] || finding?.pkgName || 'dependência')}\`) para a versão corrigida **\`${fixedVersion}\`** (ou superior compatível), execute \`go mod tidy\` quando aplicável e valide novamente a suíte de testes e o scan de segurança.`
    : 'Ainda não há uma versão corrigida publicada pelo mantenedor. Avalie mitigações compensatórias (restrição de exposição, configuração segura ou substituição da dependência) e monitore os avisos oficiais abaixo.';

  const refsSection = references.length
    ? references.map((url) => `- ${url}`).join('\n')
    : '- Nenhuma referência externa fornecida pelo scanner.';

  return [
    '## O que esta vulnerabilidade representa',
    '',
    `Foi identificada uma vulnerabilidade de severidade **${severityInfo.label} (\`${severity}\`)**. ${severityInfo.meaning}`,
    '',
    '**Descrição oficial (scanner / base de advisories):**',
    '',
    formatQuotedDescription(finding?.description),
    '',
    '## Detalhes Técnicos',
    '',
    '| Campo | Valor |',
    '| --- | --- |',
    `| **ID** | \`${sanitizeTableCell(finding?.id)}\` |`,
    `| **Severidade** | \`${severity}\` (${severityInfo.label}) |`,
    `| **Pacote(s)** | ${pkgDisplay} |`,
    `| **Versão Instalada** | \`${sanitizeTableCell(finding?.installedVersion)}\` |`,
    `| **Versão Corrigida** | \`${fixedVersion ? sanitizeTableCell(fixedVersion) : 'Não disponível'}\` |`,
    `| **CVSS** | ${cvssDisplay} |`,
    `| **Origem / Alvo** | ${sanitizeTableCell(originAndTarget)} |`,
    '',
    '## Contexto da Detecção',
    '',
    ...contextLines,
    '',
    '## Como Corrigir',
    '',
    remediation,
    '',
    '## Referências',
    '',
    refsSection,
    '',
    '---',
    '_Issue criada automaticamente pela pipeline de segurança (modo não bloqueante)._',
  ].join('\n');
}

function escapeRegExp(value) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function issueContainsVulnerabilityId(issue, vulnId) {
  const cleanId = vulnId.trim();
  if (!cleanId) return false;
  const pattern = new RegExp(`(?<![A-Za-z0-9-])${escapeRegExp(cleanId)}(?![A-Za-z0-9-])`, 'i');
  const title = typeof issue?.title === 'string' ? issue.title : '';
  const body = typeof issue?.body === 'string' ? issue.body : '';
  return pattern.test(title) || pattern.test(body);
}

function githubHeaders(token, hasBody = false) {
  const headers = {
    Authorization: `Bearer ${token}`,
    Accept: 'application/vnd.github+json',
    'X-GitHub-Api-Version': GITHUB_API_VERSION,
    'User-Agent': 'mcp-core-security-bot',
  };
  if (hasBody) {
    headers['Content-Type'] = 'application/json';
  }
  return headers;
}

async function ensureLabels({ repository, token, fetchImpl, logger }) {
  const url = `${GITHUB_API_BASE}/repos/${repository}/labels`;
  for (const label of REQUIRED_LABELS) {
    try {
      const response = await fetchImpl(url, {
        method: 'POST',
        headers: githubHeaders(token, true),
        body: JSON.stringify(label),
        signal: AbortSignal.timeout(15000),
      });
      if (!response.ok && response.status !== 422) {
        logger.warn(`[vuln-issues] Aviso ao garantir label '${label.name}': HTTP ${response.status}`);
      }
    } catch (error) {
      logger.warn(`[vuln-issues] Aviso ao criar label '${label.name}': ${error?.message ?? error}`);
    }
  }
}

async function fetchOpenSecurityIssues({ repository, token, fetchImpl, logger }) {
  const issues = [];
  for (let page = 1; page <= MAX_ISSUE_PAGES; page += 1) {
    const url = `${GITHUB_API_BASE}/repos/${repository}/issues?state=open&labels=security&per_page=100&page=${page}`;
    const response = await fetchImpl(url, {
      method: 'GET',
      headers: githubHeaders(token),
      signal: AbortSignal.timeout(20000),
    });
    if (!response.ok) {
      throw new Error(`Falha ao listar issues abertas: HTTP ${response.status}`);
    }
    const batch = await response.json();
    if (!Array.isArray(batch) || batch.length === 0) break;

    for (const item of batch) {
      if (item && !item.pull_request) {
        issues.push({ title: item.title ?? '', body: item.body ?? '' });
      }
    }
    if (batch.length < 100) break;
  }
  logger.info?.(`[vuln-issues] Issues abertas com label 'security' carregadas: ${issues.length}`);
  return issues;
}

export async function syncVulnerabilityIssues({
  findings,
  token,
  repository,
  branch,
  sha,
  runId,
  fetchImpl = fetch,
  logger = console,
} = {}) {
  const rawList = Array.isArray(findings) ? findings : [];
  const actionableFindings = mergeAndFilterFindings(rawList);
  const summary = {
    totalFindings: rawList.length,
    actionable: actionableFindings.length,
    skippedExisting: 0,
    created: 0,
    errors: [],
  };

  if (actionableFindings.length === 0) {
    logger.info?.('[vuln-issues] Nenhuma vulnerabilidade MEDIUM/HIGH/CRITICAL encontrada.');
    return summary;
  }

  if (!token || !repository || !REPOSITORY_PATTERN.test(repository)) {
    logger.warn(
      '[vuln-issues] GITHUB_TOKEN ou GITHUB_REPOSITORY ausente/inválido; criação de issues ignorada (modo não bloqueante).'
    );
    return summary;
  }

  await ensureLabels({ repository, token, fetchImpl, logger });

  let openIssues = [];
  try {
    openIssues = await fetchOpenSecurityIssues({ repository, token, fetchImpl, logger });
  } catch (error) {
    const message = `Não foi possível consultar issues existentes: ${error?.message ?? error}`;
    logger.warn(`[vuln-issues] ${message}`);
    summary.errors.push(message);
    return summary;
  }

  const context = { repository, branch, sha, runId };
  const issuesUrl = `${GITHUB_API_BASE}/repos/${repository}/issues`;

  for (const finding of actionableFindings) {
    if (openIssues.some((issue) => issueContainsVulnerabilityId(issue, finding.id))) {
      summary.skippedExisting += 1;
      continue;
    }

    const title = buildIssueTitle(finding);
    const body = buildIssueBody(finding, context);
    const labels = ['security', 'vulnerability', `severity:${finding.severity.toLowerCase()}`];

    try {
      const response = await fetchImpl(issuesUrl, {
        method: 'POST',
        headers: githubHeaders(token, true),
        body: JSON.stringify({ title, body, labels }),
        signal: AbortSignal.timeout(20000),
      });
      if (!response.ok) {
        const message = `HTTP ${response.status} ao criar issue para ${finding.id}`;
        logger.warn(`[vuln-issues] ${message}`);
        summary.errors.push(message);
        continue;
      }
      summary.created += 1;
      openIssues.push({ title, body });
    } catch (error) {
      const message = `Erro ao criar issue para ${finding.id}: ${error?.message ?? error}`;
      logger.warn(`[vuln-issues] ${message}`);
      summary.errors.push(message);
    }
  }

  return summary;
}

function readReportText(filePath, logger) {
  if (!filePath || !existsSync(filePath)) return null;
  try {
    const content = readFileSync(filePath, 'utf8');
    return content.trim() ? content : null;
  } catch (error) {
    logger.warn(`[vuln-issues] Falha ao ler relatório '${filePath}': ${error?.message ?? error}`);
    return null;
  }
}

function loadTrivyReport(filePath, sourceLabel, logger) {
  const text = readReportText(filePath, logger);
  if (!text) return [];
  try {
    return parseTrivyJson(JSON.parse(text), sourceLabel);
  } catch (error) {
    logger.warn(`[vuln-issues] JSON inválido em '${filePath}' (${sourceLabel}): ${error?.message ?? error}`);
    return [];
  }
}

function loadGovulncheckReport(filePath, logger) {
  const text = readReportText(filePath, logger);
  if (!text) return [];
  try {
    return parseGovulncheckNdjson(text);
  } catch (error) {
    logger.warn(`[vuln-issues] Erro ao processar '${filePath}' (govulncheck): ${error?.message ?? error}`);
    return [];
  }
}

async function runCli() {
  const logger = console;
  try {
    const allFindings = [
      ...loadTrivyReport(process.env.TRIVY_FS_REPORT, 'trivy-fs', logger),
      ...loadTrivyReport(process.env.TRIVY_IMAGE_REPORT, 'trivy-image', logger),
      ...loadGovulncheckReport(process.env.GOVULNCHECK_REPORT, logger),
    ];

    const summary = await syncVulnerabilityIssues({
      findings: allFindings,
      token: process.env.GITHUB_TOKEN,
      repository: process.env.GITHUB_REPOSITORY,
      branch: process.env.GITHUB_REF_NAME,
      sha: process.env.GITHUB_SHA,
      runId: process.env.GITHUB_RUN_ID,
      logger,
    });

    logger.info('[vuln-issues] Resumo:', JSON.stringify(summary));
  } catch (error) {
    logger.warn(`[vuln-issues] Erro inesperado (ignorado para não bloquear o pipeline): ${error?.message ?? error}`);
  } finally {
    process.exitCode = 0;
  }
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  await runCli();
}
