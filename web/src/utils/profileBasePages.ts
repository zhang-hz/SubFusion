/** 顶层 Base 配置页种类；DNS 与 GeoIP 页面共享同一个 Profile Base 编辑器。 */
export type ProfileBasePageKind = 'dns' | 'geoip'

export interface ProfileBasePageMeta {
  title: string
  /** ProfileBaseEditor 打开时默认选中的子 Tab。 */
  initialTab: ProfileBasePageKind
}

/**
 * 顶层 DNS / GeoIP 配置页的元数据：导航、面包屑、页面标题与默认子 Tab 共用，
 * 避免文案与入口行为不一致。
 */
export const profileBasePageMeta: Record<ProfileBasePageKind, ProfileBasePageMeta> = {
  dns: { title: 'DNS 配置', initialTab: 'dns' },
  geoip: { title: 'GeoIP 配置', initialTab: 'geoip' },
}
