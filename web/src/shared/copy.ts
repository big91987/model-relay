export type Page = 'overview' | 'models' | 'services' | 'playground' | 'videos' | 'speech' | 'keys' | 'tenants' | 'limits' | 'usage' | 'billing' | 'records';

export const PAGES: Record<Page, { title: string; description: string }> = {
  overview: { title: '工作台', description: '真实调用、已确认费用与待确认风险。' },
  models: { title: '模型托管', description: '公共模型、路由候选、租户授权与能力边界。' },
  services: { title: '供应商与服务', description: '接入已有端点，核验当前配置；不部署GPU算力。' },
  playground: { title: '调用测试', description: '仅使用应用Key，普通与SSE调用均保留同一Request ID。' },
  videos: { title: '视频任务', description: '发起文生视频或首帧图生视频；任务状态、预览与下载跨刷新保持。' },
  speech: { title: '语音合成', description: '选择系统音色、输入文本并生成 MP3；同页试听下载，费用与日志同一 Request ID。' },
  keys: { title: 'API Keys', description: '稳定应用身份、一次性秘密、诊断成员与在途请求额度。' },
  tenants: { title: '租户与成员', description: '真实邀请、人员角色、成员退出与租户暂停。' },
  limits: { title: '配额与预算', description: '次数、RPM、TPM、在途请求与费用独立生效；留空表示不限，0表示拒绝新请求。' },
  usage: { title: '用量分析', description: '确认金额与未知用量分开，筛选和导出遵循相同权限。' },
  billing: { title: '定价与账单', description: 'USD测试计价；成本和租户费用独立，历史快照不回算。' },
  records: { title: '调用日志', description: '同Request ID追踪多尝试、价格快照、拒绝和费用核对。' },
};

export const PAGE_ORDER: Page[] = ['overview', 'models', 'services', 'playground', 'videos', 'speech', 'keys', 'tenants', 'limits', 'usage', 'billing', 'records'];

export const COPY = {
  loading: '正在读取当前范围…',
  readFailed: (message: string) => `读取失败：${message}。旧数据未作为当前事实展示。`,
  retry: '重试读取',
  empty: '当前范围暂无数据',
  unknown: '未知',
  writeConfirmed: '写入已确认；正在读取当前事实。',
  writeUpdated: '写入已确认；当前范围已更新。',
  writeReadFailed: '写入已确认，但读取失败；请重试读取，不要重复写入。',
  unknownResult: '写入结果未知，请先安全读回；不要重复签发或计费。',
  operationReference: (operation: string) => `操作标识：${operation}`,
  readback: '安全读回',
  readbackFailed: '读回失败，结果仍未知。请保留操作标识并稍后重试读回。',
  rejected: (message: string) => `操作失败：${message}。非敏感草稿仍保留。`,
  selectTenant: '请先选择一个租户；跨租户全局数据仅平台管理员可读取。',
  loginHeading: '登录管理工作台',
  loginSubtitle: '人员账户管理权限与应用 API Key 分离。',
  inviteHeading: '接受租户邀请',
  inviteSubtitle: '邀请通过管理员手工交付，未发送验证邮件。已有账户须先登录后接受。',
};
