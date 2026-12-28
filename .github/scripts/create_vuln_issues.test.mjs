import { describe, it } from 'node:test';
import assert from 'node:assert/strict';

import {
  normalizeSeverity,
  isActionableSeverity,
  parseTrivyJson,
  parseGovulncheckNdjson,
  mergeAndFilterFindings,
  buildIssueTitle,
  buildIssueBody,
  syncVulnerabilityIssues,
} from './create_vuln_issues.mjs';

function createSilentLogger() {
  return {
    info() {},
    warn() {},
    error() {},
  };
}

function createJsonResponse(status, body) {
  return {
    ok: status >= 200 && status < 300,
    status,
    async json() {
      return body;
    },
  };
}

describe('normalizeSeverity', () => {
  it('should map MODERATE to MEDIUM regardless of casing and whitespace', () => {
    // Arrange
    const inputs = ['MODERATE', 'moderate', '  MoDeRaTe  '];

    // Act
    const results = inputs.map((value) => normalizeSeverity(value));

    // Assert
    assert.deepEqual(results, ['MEDIUM', 'MEDIUM', 'MEDIUM']);
  });

  it('should preserve valid severity levels normalized to uppercase', () => {
    // Arrange
    const inputs = ['critical', ' High ', 'medium', 'low', 'unknown'];

    // Act
    const results = inputs.map((value) => normalizeSeverity(value));

    // Assert
    assert.deepEqual(results, ['CRITICAL', 'HIGH', 'MEDIUM', 'LOW', 'UNKNOWN']);
  });

  it('should return UNKNOWN for unrecognized or non-string values', () => {
    // Arrange
    const inputs = ['SEVERE', '', '   ', null, undefined, 42, {}];

    // Act
    const results = inputs.map((value) => normalizeSeverity(value));

    // Assert
    assert.deepEqual(results, [
      'UNKNOWN',
      'UNKNOWN',
      'UNKNOWN',
      'UNKNOWN',
      'UNKNOWN',
      'UNKNOWN',
      'UNKNOWN',
    ]);
  });
});

describe('isActionableSeverity', () => {
  it('should return true for MEDIUM, HIGH, CRITICAL, and MODERATE', () => {
    // Arrange
    const actionable = ['MEDIUM', 'HIGH', 'CRITICAL', 'MODERATE', 'high'];

    // Act
    const results = actionable.map((level) => isActionableSeverity(level));

    // Assert
    assert.deepEqual(results, [true, true, true, true, true]);
  });

  it('should return false for LOW, UNKNOWN, and invalid values', () => {
    // Arrange
    const nonActionable = ['LOW', 'low', 'UNKNOWN', 'INFO', null, undefined];

    // Act
    const results = nonActionable.map((level) => isActionableSeverity(level));

    // Assert
    assert.deepEqual(results, [false, false, false, false, false, false]);
  });
});

describe('parseTrivyJson', () => {
  it('should parse valid vulnerabilities and extract highest CVSS score', () => {
    // Arrange
    const trivyData = {
      Results: [
        {
          Target: 'go.mod',
          Vulnerabilities: [
            {
              VulnerabilityID: 'CVE-2024-1001',
              Title: 'Example vuln',
              Description: 'Detailed description',
              Severity: 'HIGH',
              PkgName: 'golang.org/x/net',
              InstalledVersion: 'v0.19.0',
              FixedVersion: 'v0.23.0',
              PrimaryURL: 'https://nvd.nist.gov/vuln/detail/CVE-2024-1001',
              References: [
                'https://nvd.nist.gov/vuln/detail/CVE-2024-1001',
                'https://pkg.go.dev/vuln/GO-2024-1001',
                'javascript:alert(1)',
              ],
              CVSS: {
                nvd: { V2Score: 5.0, V3Score: 7.5 },
                redhat: { V3Score: 8.2 },
                other: { Score: 6.1 },
              },
            },
          ],
        },
      ],
    };

    // Act
    const findings = parseTrivyJson(trivyData, 'trivy-fs');

    // Assert
    assert.equal(findings.length, 1);
    assert.deepEqual(findings[0], {
      id: 'CVE-2024-1001',
      title: 'Example vuln',
      description: 'Detailed description',
      severity: 'HIGH',
      pkgName: 'golang.org/x/net',
      installedVersion: 'v0.19.0',
      fixedVersion: 'v0.23.0',
      target: 'go.mod',
      source: 'trivy-fs',
      references: [
        'https://nvd.nist.gov/vuln/detail/CVE-2024-1001',
        'https://pkg.go.dev/vuln/GO-2024-1001',
      ],
      cvssScore: 8.2,
    });
  });

  it('should return an empty array for empty or missing results', () => {
    // Arrange
    const inputs = [
      null,
      undefined,
      {},
      { Results: [] },
      { Results: [{ Target: 'go.mod' }] },
      { Results: [{ Target: 'go.mod', Vulnerabilities: [{ Title: 'missing id' }] }] },
    ];

    // Act
    const results = inputs.map((input) => parseTrivyJson(input));

    // Assert
    for (const result of results) {
      assert.deepEqual(result, []);
    }
  });

  it('should fall back to V2Score and Score and return null when CVSS is absent', () => {
    // Arrange
    const trivyData = {
      Results: [
        {
          Target: 'image:scan',
          Vulnerabilities: [
            {
              VulnerabilityID: 'CVE-2024-2001',
              Severity: 'MODERATE',
              CVSS: { nvd: { V2Score: 4.3 } },
            },
            {
              VulnerabilityID: 'CVE-2024-2002',
              Severity: 'LOW',
            },
          ],
        },
      ],
    };

    // Act
    const findings = parseTrivyJson(trivyData, 'trivy-image');

    // Assert
    assert.equal(findings.length, 2);
    assert.equal(findings[0].severity, 'MEDIUM');
    assert.equal(findings[0].cvssScore, 4.3);
    assert.equal(findings[0].title, 'CVE-2024-2001');
    assert.equal(findings[1].cvssScore, null);
  });
});

describe('parseGovulncheckNdjson', () => {
  it('should parse single-line NDJSON and default reachable trace to HIGH', () => {
    // Arrange
    const ndjson = [
      JSON.stringify({
        osv: {
          id: 'GO-2024-2687',
          summary: 'HTTP/2 DoS in golang.org/x/net',
          details: 'Attackers can cause excessive memory consumption.',
          affected: [
            {
              module: { path: 'golang.org/x/net' },
              ranges: [{ events: [{ introduced: '0' }, { fixed: '0.23.0' }] }],
            },
          ],
          references: [
            { url: 'https://pkg.go.dev/vuln/GO-2024-2687' },
            { url: 'file:///etc/passwd' },
          ],
        },
      }),
      JSON.stringify({
        finding: {
          osv: 'GO-2024-2687',
          fixed_version: 'v0.23.0',
          trace: [
            {
              module: 'golang.org/x/net',
              package: 'golang.org/x/net/http2',
              version: 'v0.19.0',
              function: 'ServeConn',
            },
          ],
        },
      }),
    ].join('\n');

    // Act
    const findings = parseGovulncheckNdjson(ndjson);

    // Assert
    assert.equal(findings.length, 1);
    assert.equal(findings[0].id, 'GO-2024-2687');
    assert.equal(findings[0].severity, 'HIGH');
    assert.equal(findings[0].pkgName, 'golang.org/x/net/http2');
    assert.equal(findings[0].installedVersion, 'v0.19.0');
    assert.equal(findings[0].fixedVersion, 'v0.23.0');
    assert.equal(findings[0].source, 'govulncheck');
    assert.deepEqual(findings[0].references, ['https://pkg.go.dev/vuln/GO-2024-2687']);
  });

  it('should parse multi-line concatenated JSON and default unreachable trace to MEDIUM', () => {
    // Arrange
    const multiLine = `{
  "osv": {
    "id": "GO-2024-3000",
    "summary": "Unreachable advisory with {braces} in text",
    "details": "Only imported, not called.",
    "affected": [
      {
        "module": { "path": "example.com/lib" },
        "ranges": [{ "events": [{ "fixed": "1.2.4" }] }]
      }
    ]
  }
}
{
  "finding": {
    "osv": "GO-2024-3000",
    "trace": [
      {
        "module": "example.com/lib",
        "package": "example.com/lib/sub",
        "version": "1.2.0"
      }
    ]
  }
}`;

    // Act
    const findings = parseGovulncheckNdjson(multiLine);

    // Assert
    assert.equal(findings.length, 1);
    assert.equal(findings[0].id, 'GO-2024-3000');
    assert.equal(findings[0].severity, 'MEDIUM');
    assert.equal(findings[0].fixedVersion, '1.2.4');
    assert.equal(findings[0].target, 'example.com/lib');
  });

  it('should return an empty array for empty or whitespace-only input', () => {
    // Arrange
    const inputs = ['', '   \n\t  ', null];

    // Act
    const results = inputs.map((input) => parseGovulncheckNdjson(input));

    // Assert
    assert.deepEqual(results, [[], [], []]);
  });
});

describe('mergeAndFilterFindings', () => {
  it('should filter out LOW/UNKNOWN, deduplicate by id, keep highest severity, and merge metadata', () => {
    // Arrange
    const rawFindings = [
      {
        id: 'CVE-2024-9999',
        title: 'Low noise',
        severity: 'LOW',
        pkgName: 'pkg/low',
        target: 'go.mod',
        source: 'trivy-fs',
      },
      {
        id: 'CVE-2024-5000',
        title: 'CVE-2024-5000',
        description: 'Short description',
        severity: 'MEDIUM',
        pkgName: 'golang.org/x/crypto',
        installedVersion: 'v0.17.0',
        fixedVersion: '',
        target: 'go.mod',
        source: 'trivy-fs',
        references: ['https://example.com/a', 'javascript:void(0)'],
        cvssScore: 5.3,
      },
      {
        id: 'cve-2024-5000',
        title: 'Critical crypto issue',
        description: 'Much longer detailed description from image scan',
        severity: 'CRITICAL',
        pkgName: 'stdlib/crypto',
        installedVersion: 'v0.17.0',
        fixedVersion: 'v0.21.0',
        target: 'mcp-core:scan',
        source: 'trivy-image',
        references: ['https://example.com/a', 'https://example.com/b'],
        cvssScore: 9.8,
      },
      {
        id: 'CVE-2024-6000',
        title: 'Medium finding',
        severity: 'MODERATE',
        pkgName: 'pkg/med',
        target: 'go.mod',
        source: 'govulncheck',
      },
    ];

    // Act
    const merged = mergeAndFilterFindings(rawFindings);

    // Assert
    assert.equal(merged.length, 2);
    assert.equal(merged[0].id, 'CVE-2024-5000');
    assert.equal(merged[0].severity, 'CRITICAL');
    assert.equal(merged[0].title, 'Critical crypto issue');
    assert.equal(merged[0].description, 'Much longer detailed description from image scan');
    assert.equal(merged[0].fixedVersion, 'v0.21.0');
    assert.equal(merged[0].cvssScore, 9.8);
    assert.deepEqual(merged[0].sources, ['trivy-fs', 'trivy-image']);
    assert.deepEqual(merged[0].targets, ['go.mod', 'mcp-core:scan']);
    assert.deepEqual(merged[0].packages, ['golang.org/x/crypto', 'stdlib/crypto']);
    assert.deepEqual(merged[0].references, ['https://example.com/a', 'https://example.com/b']);
    assert.equal(merged[1].id, 'CVE-2024-6000');
    assert.equal(merged[1].severity, 'MEDIUM');
  });
});

describe('buildIssueTitle', () => {
  it('should include severity, ID, sanitized single-line title, and package name', () => {
    // Arrange
    const finding = {
      id: 'CVE-2024-1234',
      severity: 'HIGH',
      title: 'Buffer\n  overflow\tin parser',
      pkgName: 'example.com/parser',
    };

    // Act
    const title = buildIssueTitle(finding);

    // Assert
    assert.equal(title, '[Security][HIGH] CVE-2024-1234: Buffer overflow in parser (example.com/parser)');
    assert.equal(/[\r\n\t]/.test(title), false);
  });

  it('should cap title length at 200 characters or fewer', () => {
    // Arrange
    const finding = {
      id: 'CVE-2024-88888',
      severity: 'CRITICAL',
      title: 'A'.repeat(260),
      pkgName: 'github.com/org/very-long-package-name',
    };

    // Act
    const title = buildIssueTitle(finding);

    // Assert
    assert.ok(title.length <= 200, `Expected length <= 200, got ${title.length}`);
    assert.ok(title.startsWith('[Security][CRITICAL] CVE-2024-88888: '));
    assert.ok(title.endsWith('...'));
  });
});

describe('buildIssueBody', () => {
  it('should include Portuguese sections, details table, workflow link, fix guidance, and safe URLs only', () => {
    // Arrange
    const finding = {
      id: 'CVE-2024-4321',
      severity: 'HIGH',
      description: 'Remote DoS via crafted payload.',
      packages: ['golang.org/x/net'],
      installedVersion: 'v0.19.0',
      fixedVersion: 'v0.23.0',
      cvssScore: 7.5,
      sources: ['trivy-fs', 'govulncheck'],
      targets: ['go.mod'],
      references: [
        'https://nvd.nist.gov/vuln/detail/CVE-2024-4321',
        'http://advisories.example.com/4321',
        'javascript:alert(1)',
        'data:text/html,<script>alert(1)</script>',
        'ftp://files.example.com/vuln',
      ],
    };
    const context = {
      repository: 'org/mcp-core',
      branch: 'main',
      sha: 'abcdef1234567890',
      runId: '987654321',
    };

    // Act
    const body = buildIssueBody(finding, context);

    // Assert
    assert.ok(body.includes('## O que esta vulnerabilidade representa'));
    assert.ok(body.includes('## Detalhes Técnicos'));
    assert.ok(body.includes('| **ID** | `CVE-2024-4321` |'));
    assert.ok(body.includes('| **Severidade** | `HIGH` (ALTA) |'));
    assert.ok(body.includes('| **Pacote(s)** | golang.org/x/net |'));
    assert.ok(body.includes('| **Versão Instalada** | `v0.19.0` |'));
    assert.ok(body.includes('| **Versão Corrigida** | `v0.23.0` |'));
    assert.ok(body.includes('| **CVSS** | 7.5 |'));
    assert.ok(body.includes('## Contexto da Detecção'));
    assert.ok(body.includes('https://github.com/org/mcp-core/actions/runs/987654321'));
    assert.ok(body.includes('## Como Corrigir'));
    assert.ok(body.includes('v0.23.0'));
    assert.ok(body.includes('## Referências'));
    assert.ok(body.includes('- https://nvd.nist.gov/vuln/detail/CVE-2024-4321'));
    assert.ok(body.includes('- http://advisories.example.com/4321'));
    assert.ok(!body.includes('javascript:'));
    assert.ok(!body.includes('data:text/html'));
    assert.ok(!body.includes('ftp://'));
  });

  it('should provide mitigation guidance when no fixed version is available', () => {
    // Arrange
    const finding = {
      id: 'CVE-2024-7777',
      severity: 'MEDIUM',
      description: '',
      pkgName: 'example.com/unfixed',
      installedVersion: '1.0.0',
      fixedVersion: '',
      references: [],
    };

    // Act
    const body = buildIssueBody(finding, {});

    // Assert
    assert.ok(body.includes('Ainda não há uma versão corrigida publicada'));
    assert.ok(body.includes('Não disponível'));
    assert.ok(body.includes('Executado fora do contexto de um workflow GitHub Actions.'));
  });
});

describe('syncVulnerabilityIssues', () => {
  it('should return cleanly without throwing or calling fetch when token is missing', async () => {
    // Arrange
    let fetchCalled = false;
    const mockFetch = async () => {
      fetchCalled = true;
      return createJsonResponse(200, []);
    };
    const findings = [
      { id: 'CVE-2024-1111', severity: 'HIGH', title: 'Test vuln', pkgName: 'pkg/a' },
    ];

    // Act
    const summary = await syncVulnerabilityIssues({
      findings,
      token: '',
      repository: 'org/mcp-core',
      fetchImpl: mockFetch,
      logger: createSilentLogger(),
    });

    // Assert
    assert.equal(fetchCalled, false);
    assert.equal(summary.actionable, 1);
    assert.equal(summary.created, 0);
    assert.equal(summary.skippedExisting, 0);
    assert.deepEqual(summary.errors, []);
  });

  it('should use boundary-safe deduplication so CVE-2024-1234 does not suppress CVE-2024-12345', async () => {
    // Arrange
    const createdIssues = [];
    const mockFetch = async (url, options = {}) => {
      if (url.endsWith('/labels')) {
        return createJsonResponse(422, { message: 'Validation Failed' });
      }
      if (options.method === 'GET' && url.includes('/issues?')) {
        return createJsonResponse(200, [
          {
            title: '[Security][HIGH] CVE-2024-1234: Existing vuln',
            body: 'Details for CVE-2024-1234.',
          },
        ]);
      }
      if (options.method === 'POST' && url.endsWith('/issues')) {
        const payload = JSON.parse(options.body);
        createdIssues.push(payload);
        return createJsonResponse(201, { id: createdIssues.length });
      }
      return createJsonResponse(404, {});
    };
    const findings = [
      { id: 'CVE-2024-1234', severity: 'HIGH', title: 'Duplicate vuln', pkgName: 'pkg/dup' },
      { id: 'CVE-2024-12345', severity: 'CRITICAL', title: 'Distinct vuln', pkgName: 'pkg/new' },
    ];

    // Act
    const summary = await syncVulnerabilityIssues({
      findings,
      token: 'test-token',
      repository: 'org/mcp-core',
      branch: 'dev',
      sha: 'deadbeef',
      runId: '12345',
      fetchImpl: mockFetch,
      logger: createSilentLogger(),
    });

    // Assert
    assert.equal(summary.actionable, 2);
    assert.equal(summary.skippedExisting, 1);
    assert.equal(summary.created, 1);
    assert.deepEqual(summary.errors, []);
    assert.equal(createdIssues.length, 1);
    assert.ok(createdIssues[0].title.includes('CVE-2024-12345'));
    assert.deepEqual(createdIssues[0].labels, ['security', 'vulnerability', 'severity:critical']);
  });

  it('should handle HTTP 500 on one issue gracefully and continue creating remaining issues', async () => {
    // Arrange
    const createdTitles = [];
    const mockFetch = async (url, options = {}) => {
      if (url.endsWith('/labels')) {
        return createJsonResponse(201, {});
      }
      if (options.method === 'GET' && url.includes('/issues?')) {
        return createJsonResponse(200, []);
      }
      if (options.method === 'POST' && url.endsWith('/issues')) {
        const payload = JSON.parse(options.body);
        if (payload.title.includes('CVE-2024-0001')) {
          return createJsonResponse(500, { message: 'Internal Server Error' });
        }
        createdTitles.push(payload.title);
        return createJsonResponse(201, { id: 99 });
      }
      return createJsonResponse(404, {});
    };
    const findings = [
      { id: 'CVE-2024-0001', severity: 'CRITICAL', title: 'Fails with 500', pkgName: 'pkg/one' },
      { id: 'CVE-2024-0002', severity: 'HIGH', title: 'Succeeds', pkgName: 'pkg/two' },
      { id: 'CVE-2024-0003', severity: 'MEDIUM', title: 'Also succeeds', pkgName: 'pkg/three' },
    ];

    // Act
    const summary = await syncVulnerabilityIssues({
      findings,
      token: 'test-token',
      repository: 'org/mcp-core',
      fetchImpl: mockFetch,
      logger: createSilentLogger(),
    });

    // Assert
    assert.equal(summary.actionable, 3);
    assert.equal(summary.created, 2);
    assert.equal(summary.skippedExisting, 0);
    assert.equal(summary.errors.length, 1);
    assert.ok(summary.errors[0].includes('HTTP 500'));
    assert.ok(summary.errors[0].includes('CVE-2024-0001'));
    assert.equal(createdTitles.length, 2);
    assert.ok(createdTitles[0].includes('CVE-2024-0002'));
    assert.ok(createdTitles[1].includes('CVE-2024-0003'));
  });
});
