export const GLOBAL_SECRET_PREFIX = 'NEXUS_GLOBAL_'
export const PROJECT_SECRET_PREFIX = 'NEXUS_'

const SECRET_PREFIX = /^NEXUS(?:_GLOBAL)?_?/

// normalizeSecretSuffix uppercases what the person types, turns spaces and
// separators into underscores and removes a prefix they may have pasted.
// The form adds the real prefix when saving.
export function normalizeSecretSuffix(value: string): string {
  let name = value.toUpperCase().replace(/[\s./-]+/g, '_')
  name = name.replace(/[^A-Z0-9_]+/g, '_').replace(/_+/g, '_').replace(/^_+|_+$/g, '')
  name = name.replace(SECRET_PREFIX, '')
  return name.replace(/^_+|_+$/g, '')
}
