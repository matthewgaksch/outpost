const SOFTWARE_VERSION_RE = /^[A-Za-z0-9._+-]+$/;

export function isAllowlistedSoftwareVersion(version: string, choices: readonly string[]): boolean {
  return SOFTWARE_VERSION_RE.test(version) && choices.includes(version);
}
