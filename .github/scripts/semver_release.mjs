import { execFileSync } from 'node:child_process';
import { appendFileSync, writeFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

const SEMVER_PATTERN = /^v?(\d+)\.(\d+)\.(\d+)(?:-(dev)\.(\d+))?$/;
const BREAKING_SUBJECT_PATTERN = /^[a-z]+(\([^)]+\))?!:/i;
const BREAKING_BODY_PATTERN = /\bBREAKING[ -]CHANGE\b/;
const FEAT_SUBJECT_PATTERN = /^feat(\([^)]+\))?:/i;
const FIX_SUBJECT_PATTERN = /^fix(\([^)]+\))?:/i;

const BUMP_WEIGHT = {
  patch: 0,
  minor: 1,
  major: 2,
};

export function parseVersion(tag) {
  if (typeof tag !== 'string') {
    return null;
  }

  const match = tag.trim().match(SEMVER_PATTERN);
  if (!match) {
    return null;
  }

  return {
    major: Number(match[1]),
    minor: Number(match[2]),
    patch: Number(match[3]),
    prerelease: match[4] ?? null,
    devNumber: match[5] !== undefined ? Number(match[5]) : null,
  };
}

function isBreakingCommit(commit) {
  const subject = commit?.subject ?? '';
  const body = commit?.body ?? '';
  return BREAKING_SUBJECT_PATTERN.test(subject) || BREAKING_BODY_PATTERN.test(body);
}

export function determineBump(commits) {
  if (!Array.isArray(commits) || commits.length === 0) {
    return 'patch';
  }

  let highestBump = 'patch';

  for (const commit of commits) {
    let bump = 'patch';
    if (isBreakingCommit(commit)) {
      bump = 'major';
    } else if (FEAT_SUBJECT_PATTERN.test(commit?.subject ?? '')) {
      bump = 'minor';
    }

    if (BUMP_WEIGHT[bump] > BUMP_WEIGHT[highestBump]) {
      highestBump = bump;
    }

    if (highestBump === 'major') {
      break;
    }
  }

  return highestBump;
}

function bumpVersion(base, bump) {
  if (bump === 'major') {
    return { major: base.major + 1, minor: 0, patch: 0 };
  }
  if (bump === 'minor') {
    return { major: base.major, minor: base.minor + 1, patch: 0 };
  }
  return { major: base.major, minor: base.minor, patch: base.patch + 1 };
}

function compareBase(a, b) {
  if (a.major !== b.major) return a.major > b.major ? 1 : -1;
  if (a.minor !== b.minor) return a.minor > b.minor ? 1 : -1;
  if (a.patch !== b.patch) return a.patch > b.patch ? 1 : -1;
  return 0;
}

function compareParsedVersions(a, b) {
  const baseDiff = compareBase(a, b);
  if (baseDiff !== 0) return baseDiff;
  if (a.prerelease === b.prerelease) {
    if (!a.prerelease) return 0;
    return a.devNumber === b.devNumber ? 0 : a.devNumber > b.devNumber ? 1 : -1;
  }
  return a.prerelease ? -1 : 1;
}

function formatBase({ major, minor, patch }) {
  return `${major}.${minor}.${patch}`;
}

export function computeNextVersion({ branch, latestTag, latestStableTag, commits = [] }) {
  if (branch !== 'main' && branch !== 'dev') {
    throw new Error(`Unsupported branch "${branch}". Expected "main" or "dev".`);
  }

  const latest = parseVersion(latestTag);
  const parsedStable = parseVersion(latestStableTag);
  const stableBase = parsedStable && !parsedStable.prerelease ? parsedStable : null;

  if (!latest && !stableBase) {
    if (branch === 'main') {
      return { tag: 'v0.1.0', version: '0.1.0', isPrerelease: false };
    }
    return { tag: 'v0.1.0-dev.1', version: '0.1.0-dev.1', isPrerelease: true };
  }

  const bump = determineBump(commits);

  if (branch === 'main') {
    let candidate = stableBase
      ? bumpVersion(stableBase, bump)
      : { major: 0, minor: 1, patch: 0 };

    if (latest && latest.prerelease === 'dev') {
      const isAheadOfStable = !stableBase || compareBase(latest, stableBase) > 0;
      if (isAheadOfStable && compareBase(latest, candidate) >= 0) {
        candidate = { major: latest.major, minor: latest.minor, patch: latest.patch };
      }
    }

    const version = formatBase(candidate);
    return { tag: `v${version}`, version, isPrerelease: false };
  }

  const targetBase = stableBase
    ? bumpVersion(stableBase, bump)
    : { major: 0, minor: 1, patch: 0 };

  let version;
  if (latest && latest.prerelease === 'dev') {
    if (compareBase(targetBase, latest) > 0) {
      version = `${formatBase(targetBase)}-dev.1`;
    } else {
      version = `${formatBase(latest)}-dev.${latest.devNumber + 1}`;
    }
  } else {
    version = `${formatBase(targetBase)}-dev.1`;
  }

  return { tag: `v${version}`, version, isPrerelease: true };
}

function formatCommitEntry(commit) {
  const subject = (commit?.subject ?? '').trim();
  const shortHash = typeof commit?.hash === 'string' && commit.hash.trim()
    ? commit.hash.trim().slice(0, 7)
    : '';
  return shortHash ? `- ${subject} (\`${shortHash}\`)` : `- ${subject}`;
}

export function generateReleaseNotes({ tag, branch, previousTag, commits = [] }) {
  const lines = [
    `# Release ${tag}`,
    '',
    `**Branch:** \`${branch}\``,
    previousTag
      ? `**Comparação:** \`${previousTag}...${tag}\``
      : '**Comparação:** Release inicial',
    '',
  ];

  const breaking = [];
  const features = [];
  const fixes = [];
  const other = [];

  for (const commit of commits) {
    const subject = (commit?.subject ?? '').trim();
    if (!subject) continue;

    if (isBreakingCommit(commit)) {
      breaking.push(formatCommitEntry(commit));
    } else if (FEAT_SUBJECT_PATTERN.test(subject)) {
      features.push(formatCommitEntry(commit));
    } else if (FIX_SUBJECT_PATTERN.test(subject)) {
      fixes.push(formatCommitEntry(commit));
    } else {
      other.push(formatCommitEntry(commit));
    }
  }

  const sections = [
    { title: '## ⚠️ Breaking Changes', items: breaking },
    { title: '## ✨ Novas Funcionalidades', items: features },
    { title: '## 🐛 Correções', items: fixes },
    { title: '## 🔧 Manutenção e Outros', items: other },
  ].filter((section) => section.items.length > 0);

  if (sections.length === 0) {
    lines.push('Nenhuma alteração registrada desde a última versão.');
  } else {
    for (const section of sections) {
      lines.push(section.title, '', ...section.items, '');
    }
  }

  return `${lines.join('\n').trimEnd()}\n`;
}

function runGit(args) {
  return execFileSync('git', args, { encoding: 'utf8' });
}

function readSemverTags() {
  const raw = runGit(['tag', '--list', 'v*', '--sort=-v:refname']);
  const tags = raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
    .map((tag) => ({ tag, parsed: parseVersion(tag) }))
    .filter((entry) => entry.parsed !== null)
    .sort((a, b) => compareParsedVersions(b.parsed, a.parsed));

  const latestTag = tags[0]?.tag ?? null;
  const latestStableTag = tags.find((entry) => !entry.parsed.prerelease)?.tag ?? null;

  return { latestTag, latestStableTag };
}

function readCommitsSince(previousTag) {
  const args = ['log', '--format=%H%x1f%s%x1f%b%x1e'];
  if (previousTag) {
    args.push(`${previousTag}..HEAD`);
  }

  const raw = runGit(args);
  if (!raw.trim()) {
    return [];
  }

  return raw
    .split('\x1e')
    .map((record) => record.trim())
    .filter(Boolean)
    .map((record) => {
      const [hash = '', subject = '', body = ''] = record.split('\x1f');
      return {
        hash: hash.trim(),
        subject: subject.trim(),
        body: body.trim(),
      };
    });
}

function main() {
  const branch = process.env.GITHUB_REF_NAME || process.argv[2] || 'dev';
  const notesPath = process.env.RELEASE_NOTES_PATH || 'release-notes.md';

  const { latestTag, latestStableTag } = readSemverTags();
  const commits = readCommitsSince(latestTag);
  const next = computeNextVersion({ branch, latestTag, latestStableTag, commits });
  const notes = generateReleaseNotes({
    tag: next.tag,
    branch,
    previousTag: latestTag,
    commits,
  });

  writeFileSync(notesPath, notes, 'utf8');

  if (process.env.GITHUB_OUTPUT) {
    const outputs = [
      `tag=${next.tag}`,
      `version=${next.version}`,
      `is_prerelease=${String(next.isPrerelease)}`,
      '',
    ].join('\n');
    appendFileSync(process.env.GITHUB_OUTPUT, outputs, 'utf8');
  }

  console.log(`Branch: ${branch}`);
  console.log(`Latest tag: ${latestTag ?? '(none)'}`);
  console.log(`Latest stable tag: ${latestStableTag ?? '(none)'}`);
  console.log(`Commits analyzed: ${commits.length}`);
  console.log(`Next version: ${next.tag} (prerelease=${next.isPrerelease})`);
  console.log(`Release notes written to: ${notesPath}`);
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  main();
}
