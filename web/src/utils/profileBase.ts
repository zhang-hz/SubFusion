import type {
  BaseGeoIPOverrides,
  BaseGeoIPPatch,
  BaseGeoXUrlOverrides,
  BaseGeoXUrlPatch,
  ProfileBaseView,
} from '../api/types'

export interface GeoIPFormValues {
  geodataMode?: 'true' | 'false'
  geodataLoader?: string
  geoAutoUpdate?: 'true' | 'false'
  geoUpdateInterval?: number | null
  geoxGeoip?: string
  geoxGeosite?: string
  geoxMmdb?: string
  geoxAsn?: string
}

const GEOX_KEYS = ['geoip', 'geosite', 'mmdb', 'asn'] as const

function sameOverrides(
  a: Record<string, unknown>,
  b: Record<string, unknown>,
): boolean {
  const keys = new Set([...Object.keys(a), ...Object.keys(b)])
  for (const key of keys) {
    if (key === 'geox-url') {
      continue
    }
    if (a[key] !== b[key]) {
      return false
    }
  }
  return true
}

/** 把 GeoIP 覆盖映射为表单值；未覆盖字段为空，由 placeholder 展示内核默认。 */
export function geoIPOverridesToForm(overrides: BaseGeoIPOverrides): GeoIPFormValues {
  const geox: BaseGeoXUrlOverrides = overrides['geox-url'] ?? {}
  const boolText = (value: boolean | undefined): 'true' | 'false' | undefined =>
    value === undefined ? undefined : value ? 'true' : 'false'
  return {
    geodataMode: boolText(overrides['geodata-mode']),
    geodataLoader: overrides['geodata-loader'],
    geoAutoUpdate: boolText(overrides['geo-auto-update']),
    geoUpdateInterval: overrides['geo-update-interval'],
    geoxGeoip: geox.geoip,
    geoxGeosite: geox.geosite,
    geoxMmdb: geox.mmdb,
    geoxAsn: geox.asn,
  }
}

/** 把 GeoIP 表单值转换为覆盖对象（用于恢复默认时的空值比较）。 */
export function geoIPFormToOverrides(values: GeoIPFormValues): BaseGeoIPOverrides {
  const clean = (value: string | undefined) => {
    const trimmed = (value ?? '').trim()
    return trimmed === '' ? undefined : trimmed
  }
  const overrides: BaseGeoIPOverrides = {}
  if (values.geodataMode !== undefined) overrides['geodata-mode'] = values.geodataMode === 'true'
  const loader = clean(values.geodataLoader)
  if (loader === 'memconservative' || loader === 'memc' || loader === 'standard') {
    overrides['geodata-loader'] = loader
  }
  if (values.geoAutoUpdate !== undefined) {
    overrides['geo-auto-update'] = values.geoAutoUpdate === 'true'
  }
  if (values.geoUpdateInterval !== undefined && values.geoUpdateInterval !== null) {
    overrides['geo-update-interval'] = values.geoUpdateInterval
  }
  const geox: BaseGeoXUrlOverrides = {}
  if (clean(values.geoxGeoip)) geox.geoip = clean(values.geoxGeoip)
  if (clean(values.geoxGeosite)) geox.geosite = clean(values.geoxGeosite)
  if (clean(values.geoxMmdb)) geox.mmdb = clean(values.geoxMmdb)
  if (clean(values.geoxAsn)) geox.asn = clean(values.geoxAsn)
  if (Object.keys(geox).length > 0) overrides['geox-url'] = geox
  return overrides
}

function sameGeoOverrides(a: BaseGeoIPOverrides, b: BaseGeoIPOverrides): boolean {
  if (!sameOverrides(a as Record<string, unknown>, b as Record<string, unknown>)) {
    return false
  }
  if ((a['geox-url'] === undefined) !== (b['geox-url'] === undefined)) {
    return false
  }
  for (const key of GEOX_KEYS) {
    if (a['geox-url']?.[key] !== b['geox-url']?.[key]) {
      return false
    }
  }
  return true
}

/**
 * 构造 GeoIP PATCH：空值表示删除 Base 覆盖（回退到内核默认），非空值写入覆盖。
 * resetRequested 时对 Base 中每个已覆盖字段发送 null。
 */
export function buildGeoIPPatch(
  values: GeoIPFormValues,
  view: ProfileBaseView,
  resetRequested: boolean,
): BaseGeoIPPatch {
  const overrides = view.geoip.overrides
  const patch: BaseGeoIPPatch = {}

  if (resetRequested) {
    if (overrides['geodata-mode'] !== undefined) patch['geodata-mode'] = null
    if (overrides['geodata-loader'] !== undefined) patch['geodata-loader'] = null
    if (overrides['geo-auto-update'] !== undefined) patch['geo-auto-update'] = null
    if (overrides['geo-update-interval'] !== undefined) patch['geo-update-interval'] = null
    if (overrides['geox-url'] !== undefined) {
      const nested: BaseGeoXUrlPatch = {}
      for (const key of GEOX_KEYS) {
        if (overrides['geox-url'][key] !== undefined) {
          nested[key] = null
        }
      }
      if (Object.keys(nested).length > 0) {
        patch['geox-url'] = nested
      }
    }
    return patch
  }

  const current = geoIPFormToOverrides(values)
  if (sameGeoOverrides(current, overrides)) {
    return patch
  }
  if (overrides['geodata-mode'] !== undefined) {
    patch['geodata-mode'] = current['geodata-mode'] ?? null
  } else if (current['geodata-mode'] !== undefined) {
    patch['geodata-mode'] = current['geodata-mode']
  }
  if (overrides['geodata-loader'] !== undefined) {
    patch['geodata-loader'] = current['geodata-loader'] ?? null
  } else if (current['geodata-loader'] !== undefined) {
    patch['geodata-loader'] = current['geodata-loader']
  }
  if (overrides['geo-auto-update'] !== undefined) {
    patch['geo-auto-update'] = current['geo-auto-update'] ?? null
  } else if (current['geo-auto-update'] !== undefined) {
    patch['geo-auto-update'] = current['geo-auto-update']
  }
  if (overrides['geo-update-interval'] !== undefined) {
    patch['geo-update-interval'] = current['geo-update-interval'] ?? null
  } else if (current['geo-update-interval'] !== undefined) {
    patch['geo-update-interval'] = current['geo-update-interval']
  }
  const currentGeox = current['geox-url'] ?? {}
  const overrideGeox = overrides['geox-url']
  const nested: BaseGeoXUrlPatch = {}
  for (const key of GEOX_KEYS) {
    if (overrideGeox?.[key] !== undefined) {
      nested[key] = currentGeox[key] ?? null
    } else if (currentGeox[key] !== undefined) {
      nested[key] = currentGeox[key]
    }
  }
  if (Object.keys(nested).length > 0) {
    patch['geox-url'] = nested
  }
  return patch
}
