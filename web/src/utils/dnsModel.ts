/**
 * DNS 模型领域纯函数的统一入口：协议规格见 ./dnsProtocols，server 语法见 ./dnsServer，
 * 策略与高级字段约束见 ./dnsPolicy。业务组件与测试从本入口导入。
 */
export * from './dnsProtocols'
export * from './dnsServer'
export * from './dnsPolicy'
