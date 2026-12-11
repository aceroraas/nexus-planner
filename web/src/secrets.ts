export const GLOBAL_SECRET_PREFIX = 'NEXUS_GLOBAL_'
export const PROJECT_SECRET_PREFIX = 'NEXUS_'

const SECRET_PREFIX = /^NEXUS(?:_GLOBAL)?_?/

// normalizeSecretSuffix uppercases what the person types, turns spaces and
// separators into underscores and removes a prefix they may have pasted.
// It keeps leading/trailing underscores while editing so they can type
// "super secreto" one key at a time; the form trims them on submit.
export function normalizeSecretSuffix(value: string): string {
  let name = value.toUpperCase().replace(/[\s./-]+/g, '_')
  name = name.replace(/[^A-Z0-9_]+/g, '_').replace(/_+/g, '_')
  name = name.replace(SECRET_PREFIX, '')
  return name
}

// secretSuffixForSubmit is the cleaned name that goes after NEXUS_ /
// NEXUS_GLOBAL_. It removes separators left at the edges.
export function secretSuffixForSubmit(value: string): string {
  return value.replace(/^_+|_+$/g, '')
}
