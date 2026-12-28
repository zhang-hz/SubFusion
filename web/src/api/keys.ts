/** TanStack Query 键按实体划分；mutation 后按实体前缀失效。 */
export const queryKeys = {
  session: ['session'] as const,
  sources: ['sources'] as const,
  source: (id: string) => ['sources', id] as const,
  routings: ['routings'] as const,
  routing: (id: string) => ['routings', id] as const,
  profiles: ['profiles'] as const,
  profile: (id: string) => ['profiles', id] as const,
  profileBase: (id: string) => ['profiles', id, 'base'] as const,
  profileDns: (id: string) => ['profiles', id, 'dns'] as const,
  settings: ['settings'] as const,
  rulesetsPending: ['rulesets', 'pending'] as const,
  rulesetDiff: (rulesetId: string) => ['rulesets', rulesetId, 'diff'] as const,
}
