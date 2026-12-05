# 详细设计文档

本目录把 [架构设计](../architecture/overview.md) 落到可实现、可测试的接口、数据结构与配置契约。

## 阅读顺序

1. [组件与接口](components.md)
2. [配置文件规范](config-files.md)
3. [mihomo 配置文件解析](mihomo-config.md)
4. [INI 解析与转换](ini-parser.md)
5. [HTTP API](http-api.md)（契约源：[OpenAPI](../api/openapi.yaml)）
6. [存储](storage.md)
7. [校验](validation.md)
8. [CLI](cli.md)

## 边界

- 本目录只写当前稳态设计与契约，不记录进度或决策过程。
- 需求与架构边界见 [软件概念](../concept.md) 与 [系统全景](../architecture/overview.md)。
- 开发与协作约束见 [AGENTS.md](../../AGENTS.md)。
