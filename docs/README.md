# SubFusion 文档

## 软件概念

- [软件概念](concept.md)

## 执行计划

- [全量团队开发计划](development-plan.md)

## 架构设计

按概念依赖顺序阅读：

1. [系统全景与运行时](architecture/overview.md)
2. [领域模型](architecture/domain-model.md)
3. [配置融合流水线](architecture/fusion-pipeline.md)
4. [INI 导入与级联](architecture/legacy-ini.md)
5. [Web UI 架构](architecture/web-ui.md)
6. [运行时接口、存储与鉴权](architecture/runtime-api-storage.md)
7. [安全与部署](architecture/security-deployment.md)

## 详细设计

- [详细设计索引](design/README.md)
- [组件与接口](design/components.md)
- [配置文件规范](design/config-files.md)
- [mihomo 配置文件解析](design/mihomo-config.md)
- [INI 解析与转换](design/ini-parser.md)
- [HTTP API](design/http-api.md)
- [OpenAPI 规范](api/openapi.yaml)
- [存储](design/storage.md)
- [校验](design/validation.md)
- [CLI](design/cli.md)

## 验证与发布

- [测试](testing.md)
- [发布](release.md)

## 约束

开发与协作约束见 [AGENTS.md](../AGENTS.md)。概念、架构、设计与验证/发布文档只写稳态内容；执行计划是独立的执行文档，不属于知识型文档。
