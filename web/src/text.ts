/** Spanish pluralization for counts shown in the UI. */
export function plural(count: number, one: string, many: string): string {
  return `${count} ${count === 1 ? one : many}`
}

export function stepsLabel(count: number): string {
  return plural(count, 'paso', 'pasos')
}

export function runsLabel(count: number): string {
  return plural(count, 'run', 'runs')
}
