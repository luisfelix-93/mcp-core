import { describe, it } from 'node:test';
import assert from 'node:assert/strict';

import {
  parseVersion,
  determineBump,
  computeNextVersion,
  generateReleaseNotes,
} from './semver_release.mjs';

describe('parseVersion', () => {
  it('should parse stable tags with and without leading v', () => {
    // Arrange
    const withV = 'v1.2.3';
    const withoutV = '1.2.3';

    // Act
    const parsedWithV = parseVersion(withV);
    const parsedWithoutV = parseVersion(withoutV);

    // Assert
    assert.deepEqual(parsedWithV, {
      major: 1,
      minor: 2,
      patch: 3,
      prerelease: null,
      devNumber: null,
    });
    assert.deepEqual(parsedWithoutV, {
      major: 1,
      minor: 2,
      patch: 3,
      prerelease: null,
      devNumber: null,
    });
  });

  it('should parse dev prerelease tags', () => {
    // Arrange
    const tag = 'v0.1.0-dev.3';

    // Act
    const parsed = parseVersion(tag);

    // Assert
    assert.deepEqual(parsed, {
      major: 0,
      minor: 1,
      patch: 0,
      prerelease: 'dev',
      devNumber: 3,
    });
  });

  it('should return null for invalid version strings and non-strings', () => {
    // Arrange
    const invalidInputs = [
      '',
      'invalid',
      'v1.2',
      'v1.2.3-alpha.1',
      'v1.2.3-dev',
      'v1.2.3.4',
      null,
      undefined,
      123,
    ];

    // Act
    const results = invalidInputs.map((input) => parseVersion(input));

    // Assert
    assert.deepEqual(results, invalidInputs.map(() => null));
  });
});

describe('determineBump', () => {
  it('should return patch for fix commits and empty commit lists', () => {
    // Arrange
    const fixCommits = [{ subject: 'fix: resolve nil pointer', body: '' }];
    const emptyCommits = [];

    // Act
    const fixBump = determineBump(fixCommits);
    const emptyBump = determineBump(emptyCommits);

    // Assert
    assert.equal(fixBump, 'patch');
    assert.equal(emptyBump, 'patch');
  });

  it('should return minor for feat commits', () => {
    // Arrange
    const commits = [
      { subject: 'fix: minor bug', body: '' },
      { subject: 'feat: add caching layer', body: '' },
    ];

    // Act
    const bump = determineBump(commits);

    // Assert
    assert.equal(bump, 'minor');
  });

  it('should return major for bang breaking commit syntax', () => {
    // Arrange
    const commits = [
      { subject: 'feat: add feature', body: '' },
      { subject: 'feat!: drop legacy endpoint', body: '' },
    ];

    // Act
    const bump = determineBump(commits);

    // Assert
    assert.equal(bump, 'major');
  });

  it('should return major for BREAKING CHANGE in commit body', () => {
    // Arrange
    const commits = [
      {
        subject: 'refactor(api): change response shape',
        body: 'BREAKING CHANGE: response field renamed to items.',
      },
    ];

    // Act
    const bump = determineBump(commits);

    // Assert
    assert.equal(bump, 'major');
  });
});

describe('computeNextVersion', () => {
  it('should initialize v0.1.0 on main and v0.1.0-dev.1 on dev when no tags exist', () => {
    // Arrange
    const emptyState = { latestTag: null, latestStableTag: null, commits: [] };

    // Act
    const mainNext = computeNextVersion({ branch: 'main', ...emptyState });
    const devNext = computeNextVersion({ branch: 'dev', ...emptyState });

    // Assert
    assert.deepEqual(mainNext, { tag: 'v0.1.0', version: '0.1.0', isPrerelease: false });
    assert.deepEqual(devNext, { tag: 'v0.1.0-dev.1', version: '0.1.0-dev.1', isPrerelease: true });
  });

  it('should increment dev prerelease counter when target base matches latest dev tag', () => {
    // Arrange
    const input = {
      branch: 'dev',
      latestTag: 'v0.1.0-dev.1',
      latestStableTag: null,
      commits: [{ subject: 'fix: adjust log formatting', body: '' }],
    };

    // Act
    const next = computeNextVersion(input);

    // Assert
    assert.deepEqual(next, { tag: 'v0.1.0-dev.2', version: '0.1.0-dev.2', isPrerelease: true });
  });

  it('should reset dev prerelease counter to dev.1 when commit bump raises target base version', () => {
    // Arrange
    const input = {
      branch: 'dev',
      latestTag: 'v1.2.4-dev.5',
      latestStableTag: 'v1.2.3',
      commits: [{ subject: 'feat: add webhook support', body: '' }],
    };

    // Act
    const next = computeNextVersion(input);

    // Assert
    assert.deepEqual(next, { tag: 'v1.3.0-dev.1', version: '1.3.0-dev.1', isPrerelease: true });
  });

  it('should promote dev prerelease tag to stable version on main', () => {
    // Arrange
    const input = {
      branch: 'main',
      latestTag: 'v0.1.0-dev.3',
      latestStableTag: null,
      commits: [{ subject: 'fix: final polish', body: '' }],
    };

    // Act
    const next = computeNextVersion(input);

    // Assert
    assert.deepEqual(next, { tag: 'v0.1.0', version: '0.1.0', isPrerelease: false });
  });

  it('should bump higher than dev prerelease on main when commits require a larger bump', () => {
    // Arrange
    const input = {
      branch: 'main',
      latestTag: 'v1.2.4-dev.3',
      latestStableTag: 'v1.2.3',
      commits: [{ subject: 'feat: add streaming tool', body: '' }],
    };

    // Act
    const next = computeNextVersion(input);

    // Assert
    assert.deepEqual(next, { tag: 'v1.3.0', version: '1.3.0', isPrerelease: false });
  });

  it('should bump stable main version for feat and BREAKING CHANGE commits', () => {
    // Arrange
    const featInput = {
      branch: 'main',
      latestTag: 'v1.2.3',
      latestStableTag: 'v1.2.3',
      commits: [{ subject: 'feat: new endpoint', body: '' }],
    };
    const breakingInput = {
      branch: 'main',
      latestTag: 'v1.2.3',
      latestStableTag: 'v1.2.3',
      commits: [
        {
          subject: 'chore: remove deprecated config',
          body: 'BREAKING CHANGE: removed legacy flag',
        },
      ],
    };

    // Act
    const featNext = computeNextVersion(featInput);
    const breakingNext = computeNextVersion(breakingInput);

    // Assert
    assert.deepEqual(featNext, { tag: 'v1.3.0', version: '1.3.0', isPrerelease: false });
    assert.deepEqual(breakingNext, { tag: 'v2.0.0', version: '2.0.0', isPrerelease: false });
  });

  it('should throw on unsupported branch names', () => {
    // Arrange
    const input = {
      branch: 'feature/foo',
      latestTag: null,
      latestStableTag: null,
      commits: [],
    };

    // Act & Assert
    assert.throws(
      () => computeNextVersion(input),
      /Unsupported branch "feature\/foo"/
    );
  });
});

describe('generateReleaseNotes', () => {
  it('should group commits under Portuguese headings and omit empty sections', () => {
    // Arrange
    const input = {
      tag: 'v2.0.0',
      branch: 'main',
      previousTag: 'v1.3.0',
      commits: [
        { hash: '1111111aaaa', subject: 'feat!: redesign auth header', body: '' },
        { hash: '2222222bbbb', subject: 'feat: add health endpoint', body: '' },
        { hash: '3333333cccc', subject: 'fix: handle timeout', body: '' },
        { hash: '4444444dddd', subject: 'docs: update README', body: '' },
      ],
    };

    // Act
    const notes = generateReleaseNotes(input);

    // Assert
    assert.ok(notes.includes('# Release v2.0.0'));
    assert.ok(notes.includes('**Branch:** `main`'));
    assert.ok(notes.includes('**Comparação:** `v1.3.0...v2.0.0`'));
    assert.ok(notes.includes('## ⚠️ Breaking Changes'));
    assert.ok(notes.includes('- feat!: redesign auth header (`1111111`)'));
    assert.ok(notes.includes('## ✨ Novas Funcionalidades'));
    assert.ok(notes.includes('- feat: add health endpoint (`2222222`)'));
    assert.ok(notes.includes('## 🐛 Correções'));
    assert.ok(notes.includes('- fix: handle timeout (`3333333`)'));
    assert.ok(notes.includes('## 🔧 Manutenção e Outros'));
    assert.ok(notes.includes('- docs: update README (`4444444`)'));
  });

  it('should omit sections that have no matching commits', () => {
    // Arrange
    const input = {
      tag: 'v1.0.1',
      branch: 'dev',
      previousTag: 'v1.0.0',
      commits: [{ hash: 'abcdef123456', subject: 'fix: typo in response', body: '' }],
    };

    // Act
    const notes = generateReleaseNotes(input);

    // Assert
    assert.ok(notes.includes('## 🐛 Correções'));
    assert.ok(!notes.includes('## ⚠️ Breaking Changes'));
    assert.ok(!notes.includes('## ✨ Novas Funcionalidades'));
    assert.ok(!notes.includes('## 🔧 Manutenção e Outros'));
  });

  it('should render fallback text when there are no commits', () => {
    // Arrange
    const input = {
      tag: 'v0.1.0-dev.1',
      branch: 'dev',
      previousTag: null,
      commits: [],
    };

    // Act
    const notes = generateReleaseNotes(input);

    // Assert
    assert.ok(notes.includes('**Comparação:** Release inicial'));
    assert.ok(notes.includes('Nenhuma alteração registrada desde a última versão.'));
  });
});
