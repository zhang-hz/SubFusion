/** 顶层配置页种类：DNS 使用 DNS 模型编辑器，GeoIP 复用 Profile Base 编辑器。 */
export type ProfileBasePageKind = 'dns' | 'geoip'

export interface ProfileBasePageMeta {
  title: string
}

/**
 * 顶层 DNS / GeoIP 配置页的标题元数据：导航、面包屑与页面标题共用，
 * 避免文案与入口行为不一致。
 */
export const profileBasePageMeta: Record<ProfileBasePageKind, ProfileBasePageMeta> = {
  dns: { title: 'DNS 配置' },
  geoip: { title: 'GeoIP 配置' },
}
