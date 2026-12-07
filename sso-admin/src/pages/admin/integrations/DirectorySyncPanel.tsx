import { useEffect, useMemo, useState } from 'react';
import {
  App as AntdApp,
  Alert,
  AutoComplete,
  Button,
  Card,
  Collapse,
  Form,
  Input,
  Modal,
  Pagination,
  Progress,
  Select,
  Space,
  Spin,
  Statistic,
  Switch,
  Table,
  Tag,
  Tooltip,
  Tree,
  TreeSelect,
} from 'antd';
import {
  ApiOutlined,
  ApartmentOutlined,
  DeleteOutlined,
  EditOutlined,
  HistoryOutlined,
  PlayCircleOutlined,
  ReloadOutlined,
  SaveOutlined,
  SyncOutlined,
  TeamOutlined,
  PlusOutlined,
} from '@ant-design/icons';
import {
  directorySyncApi,
  type DepartmentGroupMapping,
  type DepartmentMapping,
  type DirectoryDepartment,
  type DirectorySyncConfig,
  type DirectorySyncLog,
  type DirectorySyncSummary,
  type SyncPreviewDept,
  type UserImportPreview,
  type UserImportPreviewItem,
  type BufferConflictInfo,
} from '@/api/directorySync';
import { orgApi, userGroupApi, type Department, type UserGroup } from '@/api/misc';
import { cardStyle, footerStyle, SectionHead } from './_shared';

const defaultMapping: Record<string, string> = {
  external_id: 'externalId',
  username: 'userId',
  nickname: 'userName',
  email: 'email',
  given_name: 'givenName',
  surname: 'surname',
  phone: 'phone',
  position: 'position',
  department_path: 'departmentPath',
  department_paths: 'departmentPaths',
  active: 'isActive',
};

const mappingRows = [
  { key: 'external_id', label: '外部唯一 ID', required: true },
  { key: 'username', label: '登录账号来源', required: true },
  { key: 'nickname', label: '姓名' },
  { key: 'email', label: '邮箱' },
  { key: 'given_name', label: '名（given name，可选）' },
  { key: 'surname', label: '姓（surname，可选）' },
  { key: 'phone', label: '手机号' },
  { key: 'position', label: '职位' },
  { key: 'department_path', label: '主部门路径' },
  { key: 'department_paths', label: '多部门路径' },
  { key: 'active', label: '在职状态' },
];

const remoteFieldOptions = [
  'externalId',
  'userId',
  'userName',
  'name',
  'email',
  'givenName',
  'surname',
  'firstName',
  'lastName',
  'phone',
  'mobile',
  'position',
  'department',
  'departmentPath',
  'departmentPaths',
  'isActive',
  'active',
  'officeCity',
].map((v) => ({ label: v, value: v }));

// 用户组规则归一化：老配置只有单个 remote_path，统一合并进 remote_paths 数组，供多选 UI 使用。
function normalizeGroupRules(list?: DepartmentGroupMapping[] | null): DepartmentGroupMapping[] {
  return (list || []).map((r) => {
    const paths: string[] = [];
    const push = (p?: string) => {
      const v = (p || '').trim();
      if (v && !paths.includes(v)) paths.push(v);
    };
    (r.remote_paths || []).forEach(push);
    push(r.remote_path);
    return { remote_paths: paths, group_ids: (r.group_ids || []).filter(Boolean) } as DepartmentGroupMapping;
  });
}

// 多选部门时，「范围」列的语义：全部含子部门 → sub；全部仅本部门 → exact；混合则不显示（保持原样）。
function groupRuleScope(paths: string[]): 'sub' | 'exact' | 'mixed' | 'empty' {
  if (!paths.length) return 'empty';
  const subs = paths.filter((p) => p.endsWith('/*')).length;
  if (subs === paths.length) return 'sub';
  if (subs === 0) return 'exact';
  return 'mixed';
}

function deptTreeData(list: DirectoryDepartment[]): any[] {
  return list.map((d) => ({
    title: d.name,
    value: d.path,
    key: d.path,
    children: d.children?.length ? deptTreeData(d.children) : undefined,
  }));
}

// 同步范围多选标签：远端部门未拉取时 antd 会退化成显示原始 value（形如 /南区），
// 这里统一去掉前导斜杠，并用 antd 原生类名保证样式一致。
function scopeTagRender(props: any) {
  const raw = typeof props.label === 'string' || typeof props.label === 'number' ? String(props.label) : '';
  const text = raw ? raw.replace(/^\/+/, '') : props.label;
  return (
    <span className="ant-select-selection-item" title={raw || undefined}>
      <span className="ant-select-selection-item-content">{text}</span>
      {props.closable ? (
        <span
          className="ant-select-selection-item-remove"
          onMouseDown={(e) => e.preventDefault()}
          onClick={(e) => {
            e.stopPropagation();
            props.onClose?.();
          }}
        >
          ×
        </span>
      ) : null}
    </span>
  );
}

function localDeptTreeData(list: Department[]): any[] {  return list.map((d) => ({
    title: d.name,
    value: d.id,
    key: d.id,
    children: d.children?.length ? localDeptTreeData(d.children) : undefined,
  }));
}

// 将后端返回的「选中部门 → 用户」预览树转换为 AntD Tree 数据。
function toPreviewTreeData(depts: SyncPreviewDept[]): any[] {
  return depts.map((d) => {
    const children: any[] = [];
    if (d.children?.length) {
      children.push(...toPreviewTreeData(d.children));
    }
    (d.users || []).forEach((u, idx) => {
      children.push({
        key: `${d.remote_path}::u::${u.username || idx}`,
        isLeaf: true,
        title: (
          <span>
            <span style={{ fontWeight: 500 }}>{u.name || u.username}</span>
            {u.username ? <span style={{ color: '#94a3b8', margin: '0 6px' }}>@{u.username}</span> : null}
            <Tag
              color={u.status === 'create' ? 'green' : u.status === 'skipped' ? 'default' : 'blue'}
              style={{ marginInlineStart: 4 }}
            >
              {u.status === 'create' ? '新建' : u.status === 'skipped' ? '跳过' : '更新'}
            </Tag>
          </span>
        ),
      });
    });
    return {
      key: d.remote_path,
      title: (
        <span>
          <b>{d.remote_name}</b>
          <Tag style={{ marginInlineStart: 6 }}>{d.user_count} 用户</Tag>
        </span>
      ),
      children: children.length ? children : undefined,
    };
  });
}

// 待创建部门：在「部门匹配」中登记，但不立即建库；真正落库要等到立即同步且该部门下有用户时才创建。
interface PendingDept {
  key: string; // `${parent_id || 'root'}::${name}` 去重键
  id: string; // 临时 ID（pending-xxx），仅前端会话内使用
  name: string;
  parent_id?: string;
}

// 把「待创建部门」合并进本地部门树，供匹配下拉展示与选择（不调用后端，不真正建库）。
function mergePendingDepts(list: Department[], pending: Record<string, PendingDept>): any[] {
  const byParent: Record<string, PendingDept[]> = {};
  Object.values(pending).forEach((p) => {
    const pk = p.parent_id || '';
    (byParent[pk] = byParent[pk] || []).push(p);
  });
  const build = (arr: Department[]): any[] =>
    arr.map((d) => {
      const kids = d.children?.length ? build(d.children) : [];
      const pend = (byParent[d.id] || []).map((p) => ({
        title: `🆕 ${p.name}（待创建）`,
        value: p.id,
        key: p.id,
      }));
      const children = [...kids, ...pend];
      return {
        title: d.name,
        value: d.id,
        key: d.id,
        children: children.length ? children : undefined,
      };
    });
  const roots = build(list);
  const rootPend = (byParent[''] || []).map((p) => ({
    title: `🆕 ${p.name}（待创建）`,
    value: p.id,
    key: p.id,
  }));
  return [...roots, ...rootPend];
}

// 同步日志状态 → 中文标签。后端 status 取值：running / success / partial_success / failed / skipped。
const SYNC_STATUS_META: Record<string, { color: string; text: string }> = {
  success: { color: 'success', text: '成功' },
  partial_success: { color: 'warning', text: '部分成功' },
  failed: { color: 'error', text: '失败' },
  running: { color: 'processing', text: '运行中' },
  skipped: { color: 'default', text: '已跳过' },
};

// 触发来源 → 中文标签。老数据没有 trigger_type 字段，统一按「手动」显示。
const SYNC_TRIGGER_META: Record<string, string> = {
  manual: '手动',
  scheduled: '定时 02:00',
  import: '用户导入',
};

function emptyConfig(): DirectorySyncConfig {
  return {
    enabled: false,
    platform_type: 'wecom_attendance',
    base_url: '',
    api_key: '',
    selected_department_paths: [],
    strip_prefix: '',
    mount_department_id: '',
    deactivate_missing: true,
    username_strategy: 'smart_pinyin',
    email_strategy: '',
    email_domain: '',
    field_mapping: defaultMapping,
    mapping_mode: false,
    department_mappings: [],
    default_group_ids: [],
    group_mappings: [],
  };
}

function flattenRemoteDepts(
  list: DirectoryDepartment[],
  depth = 0,
): { path: string; name: string; external_id: string; depth: number }[] {
  const out: { path: string; name: string; external_id: string; depth: number }[] = [];
  list.forEach((d) => {
    out.push({ path: d.path, name: d.name, external_id: d.external_id || d.id, depth });
    if (d.children?.length) {
      out.push(...flattenRemoteDepts(d.children, depth + 1));
    }
  });
  return out;
}

function filterRemoteDeptTree(list: DirectoryDepartment[], roots: string[]): DirectoryDepartment[] {
  const selected = roots.map((p) => p.trim()).filter(Boolean);
  if (selected.length === 0) return list;
  const walk = (items: DirectoryDepartment[]): DirectoryDepartment[] => {
    const out: DirectoryDepartment[] = [];
    for (const dept of items) {
      if (selected.includes(dept.path)) {
        out.push({ ...dept, children: undefined });
        continue;
      }
      // 不在手动映射弹窗里显示未选中的企业根祖先；
      // 直接把选中的北区/南区等作为可映射根节点。
      out.push(...walk(dept.children || []));
    }
    return out;
  };
  return walk(list);
}

// 按名称（忽略大小写/空格）在本地部门树中查找同名部门，返回其 ID；找不到返回空串。
function findLocalDeptByName(list: Department[], name: string): string {
  const target = name.trim().toLowerCase();
  const search = (arr: Department[]): string => {
    for (const d of arr) {
      if ((d.name || '').trim().toLowerCase() === target) {
        return d.id;
      }
      if (d.children?.length) {
        const r = search(d.children);
        if (r) return r;
      }
    }
    return '';
  };
  return search(list);
}

// 连接配置相关字段，单独保存 / 测试时只校验这些
const CONNECTION_FIELDS = [
  'enabled',
  'platform_type',
  'base_url',
  'api_key',
  'deactivate_missing',
  'username_strategy',
  'email_strategy',
  'email_domain',
  'selected_department_paths',
  'strip_prefix',
  'mount_department_id',
];

export default function DirectorySyncPanel() {
  const { message, modal } = AntdApp.useApp();
  const [form] = Form.useForm<DirectorySyncConfig>();
  const selectedDepartmentPaths = Form.useWatch('selected_department_paths', form) || [];
  const stripPrefix = Form.useWatch('strip_prefix', form) || '';
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [savingConn, setSavingConn] = useState(false);
  const [testing, setTesting] = useState(false);
  const [loadingRemote, setLoadingRemote] = useState(false);
  const [syncing, setSyncing] = useState<'preview' | 'run' | 'import' | 'sync' | null>(null);
  const [remoteDepartments, setRemoteDepartments] = useState<DirectoryDepartment[]>([]);
  const [localDepartments, setLocalDepartments] = useState<Department[]>([]);
  const [userGroups, setUserGroups] = useState<UserGroup[]>([]);
  const [summary, setSummary] = useState<DirectorySyncSummary | null>(null);
  const [summaryDetailType, setSummaryDetailType] = useState<'skipped' | 'disabled' | 'failed' | null>(null);
  const [importPreview, setImportPreview] = useState<UserImportPreview | null>(null);
  const [importKeyword, setImportKeyword] = useState('');
  const [importDepartment, setImportDepartment] = useState<string>();
  const [importPage, setImportPage] = useState(1);
  const [importPageSize, setImportPageSize] = useState(15);
  const [importLoading, setImportLoading] = useState(false);
  const [importProgress, setImportProgress] = useState(0);
  const [selectedRowKeys, setSelectedRowKeys] = useState<string[]>([]);
  const [importGroupIds, setImportGroupIds] = useState<string[]>([]);
  // 默认用户组：独立状态驱动下拉显示，保证重开弹窗不回退（与 form.default_group_ids 双向同步）
  const [defaultGroupIds, setDefaultGroupIds] = useState<string[]>([]);
  // 用户名/邮箱行内编辑态
  const [editingKey, setEditingKey] = useState<string | null>(null);
  const [editField, setEditField] = useState<'username' | 'email'>('username');
  const [editValue, setEditValue] = useState('');
  const [editSaving, setEditSaving] = useState(false);
  // 用户名/邮箱冲突处理态（关联/重命名/取消）
  const [conflictOpen, setConflictOpen] = useState(false);
  const [conflictRecord, setConflictRecord] = useState<UserImportPreviewItem | null>(null);
  const [conflictField, setConflictField] = useState<'username' | 'email'>('username');
  const [conflictInfo, setConflictInfo] = useState<BufferConflictInfo | null>(null);
  const [conflictSaving, setConflictSaving] = useState(false);
  const [logs, setLogs] = useState<DirectorySyncLog[]>([]);
  const [mappingOpen, setMappingOpen] = useState(false);
  const [logsOpen, setLogsOpen] = useState(false);
  const [matchOpen, setMatchOpen] = useState(false);
  const [summaryOpen, setSummaryOpen] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [expandedPaths, setExpandedPaths] = useState<Set<string>>(new Set());
  // 新建本地部门（用于映射时本地不存在对应部门）
  const [createOpen, setCreateOpen] = useState(false);
  const [createForPath, setCreateForPath] = useState<string | null>(null);
  const [createName, setCreateName] = useState('');
  const [createParent, setCreateParent] = useState<string | undefined>(undefined);
  const [creating, setCreating] = useState(false);
  const [createSearch, setCreateSearch] = useState(''); // 下拉框搜索词，作为新建默认值
  // 部门匹配（手动映射模式）状态，单独保存，避免与表单字段耦合
  const [mappingMode, setMappingMode] = useState(false);
  const [departmentMappings, setDepartmentMappings] = useState<DepartmentMapping[]>([]);
  const [mappingDraft, setMappingDraft] = useState<Record<string, { include: boolean; local_id: string }>>({});
  // 待创建部门（仅登记，不立即建库；立即同步且有用户时才真正创建）
  const [pendingDepts, setPendingDepts] = useState<Record<string, PendingDept>>({});
  // 按部门分配用户组规则（独立状态，与 default_group_ids 一样驱动下拉并保存）
  const [groupRuleOpen, setGroupRuleOpen] = useState(false);
  const [groupRules, setGroupRules] = useState<DepartmentGroupMapping[]>([]);
  const [savingGroupRules, setSavingGroupRules] = useState(false);

  const platformType = Form.useWatch('platform_type', form);
  const localTree = useMemo(() => localDeptTreeData(localDepartments), [localDepartments]);
  // 合并待创建部门后的下拉树，供「映射到本地部门」选择
  const combinedLocalTree = useMemo(
    () => mergePendingDepts(localDepartments, pendingDepts),
    [localDepartments, pendingDepts],
  );
  const matchedCount = useMemo(
    () =>
      departmentMappings.filter(
        (m) => m.include && (m.local_department_id || (m.create_local && m.new_dept_name)),
      ).length,
    [departmentMappings],
  );
  // 「部门 → 用户组」规则里部门路径的候选：每个远端部门给两条——仅本部门、含全部子部门

  const load = async () => {
    setLoading(true);
    try {
      const [cfg, depts, syncLogs, groups] = await Promise.all([
        directorySyncApi.config(),
        orgApi.tree(),
        directorySyncApi.logs(),
        userGroupApi.list(),
      ]);
      // 用户组按 sort_order、名称排序，保证「默认一个用户组」取的是稳定且合理的第一组
      const sortedGroups = [...groups].sort(
        (a, b) => (a.sort_order ?? 0) - (b.sort_order ?? 0) || a.name.localeCompare(b.name),
      );
      setUserGroups(sortedGroups);
      // 未配置默认用户组时**保持为空**，不再"自动选中第一个组"。
      // 旧行为是取排序第一的组（线上恰好是「销售」）静默填进表单，任何一次保存都会把它写进配置，
      // 于是此后所有同步/导入/扫码建号的新用户都被加进「销售」组，且界面上看不出是谁设的。
      // 默认组属于"会改用户权限"的配置，必须由管理员显式选择。
      const resolvedDefaultGroupIds = cfg.default_group_ids ?? [];
      setDefaultGroupIds(resolvedDefaultGroupIds);
      form.setFieldsValue({
        ...emptyConfig(),
        ...cfg,
        api_key: '',
        api_key_set: !!cfg.api_key_set,
        field_mapping: { ...defaultMapping, ...cfg.field_mapping },
        default_group_ids: resolvedDefaultGroupIds,
      });
      setLocalDepartments(depts);
      setLogs(syncLogs);
      setMappingMode(!!cfg.mapping_mode);
      setDepartmentMappings(cfg.department_mappings || []);
      setGroupRules(normalizeGroupRules(cfg.group_mappings));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const buildSavePayload = (values: DirectorySyncConfig): DirectorySyncConfig => {
    const payload: DirectorySyncConfig = {
      ...emptyConfig(),
      ...values,
      api_key_set: undefined,
      selected_department_paths: values.selected_department_paths || [],
      field_mapping: { ...defaultMapping, ...(values.field_mapping || {}) },
    };
    return payload;
  };

  // 通用保存：校验指定字段（缺省则校验全表单），并补齐其他字段避免误清空
  // 检测「去除远端路径前缀」是否把某个已勾选的部门整条裁掉。
  // 病因：前缀填成业务部门（如 /南区），而该部门又被勾选为同步根时，
  // 后端 localDepartmentPath 会把它裁成空串、整条映射被跳过 →
  // 表现为「勾了多个部门却只同步了一个」，且界面上完全看不出原因。
  // 这里提前拦下并解释清楚，避免用户点了保存还一头雾水。
  const findStripPrefixConflict = (
    stripPrefix: string | undefined,
    mappings: DepartmentMapping[],
    selectedPaths: string[],
  ): string | null => {
    const strip = String(stripPrefix || '').trim().replace(/^\/+|\/+$/g, '');
    if (!strip) return null;
    const same = (p: string) => String(p || '').trim().replace(/^\/+|\/+$/g, '') === strip;
    if (mappingMode) {
      const hit = (mappings || []).find((m) => m?.include && same(m.remote_path));
      if (hit) return hit.remote_path;
      return null;
    }
    const hit = (selectedPaths || []).find(same);
    return hit || null;
  };

  const saveConfig = async (fields?: string[], silent = false) => {
    const values = await form.validateFields(fields);
    // 无论指定字段还是完整保存，都先合并 form.getFieldsValue(true)——
    // 保证 default_group_ids 等未绑定 Form.Item、仅由 setFieldsValue 维护的字段，
    // 在完整保存(fields=undefined)时也能进入 payload，避免被空值冲掉后端配置。
    const allValues: DirectorySyncConfig = {
      ...(form.getFieldsValue(true) as DirectorySyncConfig),
      ...(values as DirectorySyncConfig),
    };
    // 提前拦下「前缀吞掉已勾选部门」的自相矛盾配置，给出可操作的解释。
    const conflict = findStripPrefixConflict(
      allValues.strip_prefix,
      departmentMappings,
      allValues.selected_department_paths || [],
    );
    if (conflict) {
      message.error({
        content: `『去除远端路径前缀』填的是 ${allValues.strip_prefix}，正好等于已勾选的部门 ${conflict}，会把该部门整条裁掉（同步时一个人都不会导入）。请清空该前缀，或改填它的上级部门（如公司根部门）。`,
        duration: 8,
      });
      throw new Error('strip_prefix 与同步部门冲突');
    }
    setSaving(true);
    try {
      const payload = buildSavePayload(allValues);
      payload.mapping_mode = mappingMode;
      payload.department_mappings = departmentMappings;
      payload.group_mappings = groupRules;
      const saved = await directorySyncApi.saveConfig(payload);
      form.setFieldsValue({
        ...saved,
        api_key: '',
        field_mapping: { ...defaultMapping, ...saved.field_mapping },
      });
      setDefaultGroupIds(saved.default_group_ids || []);
      if (!silent) message.success('已保存');
    } finally {
      setSaving(false);
    }
  };

  // 连接配置区：只保存连接相关字段
  const saveConnection = async () => {
    setSavingConn(true);
    try {
      await saveConfig(CONNECTION_FIELDS);
    } finally {
      setSavingConn(false);
    }
  };

  // 用户组分配规则：增删改 + 保存（绕过表单校验，直接提交整份配置，避免被连接配置的必填项卡住）
  const updateGroupRule = (idx: number, patch: Partial<DepartmentGroupMapping>) => {
    setGroupRules((prev) => prev.map((r, i) => (i === idx ? { ...r, ...patch } : r)));
  };

  const saveGroupRules = async () => {
    const cleaned = groupRules
      .map((r) => {
        const paths: string[] = [];
        (r.remote_paths || []).forEach((p) => {
          const v = (p || '').trim();
          if (v && !paths.includes(v)) paths.push(v);
        });
        return {
          // 两字段都写：后端优先 remote_paths，remote_path 仅作老版本兼容的冗余。
          remote_paths: paths,
          remote_path: paths[0] || '',
          group_ids: (r.group_ids || []).filter(Boolean),
        };
      })
      .filter((r) => r.remote_paths.length > 0 && r.group_ids.length > 0);
    setSavingGroupRules(true);
    try {
      const current = form.getFieldsValue(true) as DirectorySyncConfig;
      const payload = buildSavePayload({ ...current, group_mappings: cleaned });
      payload.mapping_mode = mappingMode;
      payload.department_mappings = departmentMappings;
      payload.group_mappings = cleaned;
      const saved = await directorySyncApi.saveConfig(payload);
      setGroupRules(normalizeGroupRules(saved.group_mappings));
      form.setFieldsValue({
        ...saved,
        api_key: '',
        field_mapping: { ...defaultMapping, ...saved.field_mapping },
      });
      message.success('用户组规则已保存');
      setGroupRuleOpen(false);
    } finally {
      setSavingGroupRules(false);
    }
  };

  // 测试连接：先保存，再拉一次部门检验连通性
  const testConnection = async () => {
    setTesting(true);
    try {
      await saveConfig(CONNECTION_FIELDS);
      const depts = await directorySyncApi.departments();
      const count = Array.isArray(depts) ? depts.length : 0;
      message.success(`连接成功，已读取到 ${count} 个顶级部门`);
    } catch (e: any) {
      message.error(e?.message || '连接测试失败，请检查 CorpID / Secret 是否正确');
    } finally {
      setTesting(false);
    }
  };

  const loadRemoteDepartments = async () => {
    // 拉取部门时不能要求「同步部门」已选，只校验连接相关字段
    setLoadingRemote(true);
    try {
      await saveConfig(CONNECTION_FIELDS);
      const depts = await directorySyncApi.departments();
      setRemoteDepartments(depts);
      const current = form.getFieldsValue(['strip_prefix', 'selected_department_paths']) as DirectorySyncConfig;
      // 企微通常只有一个公司根节点（如 /FIT2CLOUD）：默认裁掉公司名，在 OneAuth 挂载部门下
      // 直接创建南区/一体机研发部等子树。
      // 但绝不能把某个**被勾选为同步部门**的业务部门当成前缀——那样 localDepartmentPath
      // 会把它裁成空串，后端整条映射被跳过，表现就是「勾了这个部门却一个人都不同步」。
      if (!current.strip_prefix && depts.length === 1 && depts[0]?.path) {
        const rootPath = String(depts[0].path).trim();
        const selected = (current.selected_department_paths || []).map((p: string) => String(p).trim());
        const isSelectedScope = selected.some((p) => p === rootPath);
        if (!isSelectedScope) {
          form.setFieldValue('strip_prefix', rootPath);
        }
      }
      message.success('已拉取部门');
    } catch (e: any) {
      message.error(e?.message || '拉取远端部门失败');
    } finally {
      setLoadingRemote(false);
    }
  };

  // 用户导入：一次性拉取全部待同步用户（后端按页返回，这里循环取完），仅分析不修改数据库。
  // 拉回后翻页与搜索均在本地完成，不再请求后端。
  // 点击即弹框（弹框内展示加载态），不再让按钮转圈等待全部数据。
  const loadImportPreview = async (keepExisting = false) => {
    setImportOpen(true);
    setImportLoading(true);
    setImportProgress(0);
    setSelectedRowKeys([]);
    if (!keepExisting) setImportPreview(null);
    try {
      // 静默保存当前表单配置（不弹"已保存"，避免与导入动作混淆），使预览反映最新选择
      await saveConfig(undefined, true);
      const progressTimer = setInterval(() => {
        setImportProgress((p) => {
          if (p >= 90) return p;
          return p + 10;
        });
      }, 300);
      // 循环拉取所有页，拼接成完整列表
      const all: UserImportPreviewItem[] = [];
      const seen = new Set<string>();
      let total = 0;
      let syncAt = '';
      let defaultPassword = '';
      let p = 1;
      do {
        const r = await directorySyncApi.userImportPreview({ page: p, page_size: 200 });
        if (p === 1) {
          total = r.total;
          syncAt = r.sync_at;
          defaultPassword = r.default_password;
        }
        if (r.users.length === 0) break; // 防止 total 与实际不符时的死循环
        for (const u of r.users) {
          if (!u.external_id || seen.has(u.external_id)) continue;
          seen.add(u.external_id);
          all.push(u);
        }
        p++;
      } while (all.length < total && total > 0);
      clearInterval(progressTimer);
      setImportProgress(100);
      setImportPreview({
        sync_at: syncAt,
        progress: 100,
        total: all.length,
        page: 1,
        page_size: importPageSize,
        default_password: defaultPassword,
        users: all,
      });
      setImportPage(1);
      setImportKeyword('');
      setImportDepartment(undefined);
    } catch (e: any) {
      message.error(e?.message || '加载用户导入预览失败');
      setImportOpen(false);
    } finally {
      setImportLoading(false);
    }
  };

  const doPreview = async () => {
    await loadImportPreview();
  };

  // 本地过滤 + 本地分页：全部用户已在 loadImportPreview 中拉回，翻页/搜索不再请求后端
  const importDepartmentOptions = useMemo(() => {
    const paths = new Set<string>();
    for (const user of importPreview?.users || []) {
      for (const path of user.groups || []) {
        const value = path.trim();
        if (value) paths.add(value);
      }
    }
    const trimDisplayPrefix = (path: string) => {
      const prefix = stripPrefix.trim().replace(/^\/+|\/+$/g, '');
      const normalized = path.trim().replace(/^\/+|\/+$/g, '');
      if (!prefix) return normalized;
      if (normalized === prefix) return normalized.split('/').pop() || normalized;
      if (normalized.startsWith(`${prefix}/`)) return normalized.slice(prefix.length + 1);
      return normalized;
    };
    return [...paths].sort((a, b) => a.localeCompare(b, 'zh-CN')).map((path) => ({
      label: trimDisplayPrefix(path),
      value: path,
    }));
  }, [importPreview, stripPrefix]);

  const filteredImportItems = useMemo(() => {
    const kw = importKeyword.trim().toLowerCase();
    return (importPreview?.users || []).filter(
      (it) => {
        const inDepartment = !importDepartment || (it.groups || []).some(
          (path) => path === importDepartment || path.startsWith(`${importDepartment}/`),
        );
        if (!inDepartment) return false;
        if (!kw) return true;
        return (
          it.username.toLowerCase().includes(kw) ||
          it.name.toLowerCase().includes(kw) ||
          (it.email || '').toLowerCase().includes(kw) ||
          it.external_id.toLowerCase().includes(kw) ||
          (it.source_username || '').toLowerCase().includes(kw)
        );
      },
    );
  }, [importPreview, importKeyword, importDepartment]);

  // “仅选当前筛选”必须替换旧选择，避免切换部门后把不可见用户悄悄带入导入请求。
  const selectFilteredUsers = () => {
    setSelectedRowKeys(filteredImportItems.map((user) => user.external_id));
  };

  // 需要跨部门合并时由用户显式追加，不再把追加行为伪装成“全选当前筛选”。
  const appendFilteredUsers = () => {
    const keys = new Set(selectedRowKeys);
    filteredImportItems.forEach((user) => keys.add(user.external_id));
    setSelectedRowKeys([...keys]);
  };

  const unselectFilteredUsers = () => {
    const filtered = new Set(filteredImportItems.map((user) => user.external_id));
    setSelectedRowKeys((keys) => keys.filter((key) => !filtered.has(key)));
  };

  const selectedCurrentCount = useMemo(() => {
    const selected = new Set(selectedRowKeys);
    return filteredImportItems.filter((user) => selected.has(user.external_id)).length;
  }, [filteredImportItems, selectedRowKeys]);

  const selectedHiddenCount = Math.max(0, selectedRowKeys.length - selectedCurrentCount);

  const importSelectionSummary = (ids: string[]) => {
    const selected = ids.length > 0 ? new Set(ids) : null;
    const counts = new Map<string, number>();
    for (const user of importPreview?.users || []) {
      if (selected && !selected.has(user.external_id)) continue;
      const path = user.department || user.groups?.[0] || '未匹配部门';
      const parts = path.split('/').map((part) => part.trim()).filter(Boolean);
      const scope = parts.length > 1 ? parts[1] : (parts[0] || '未匹配部门');
      counts.set(scope, (counts.get(scope) || 0) + 1);
    }
    return [...counts.entries()]
      .sort((a, b) => b[1] - a[1])
      .map(([name, count]) => `${name} ${count} 人`)
      .join('、');
  };

  const importPageItems = useMemo(() => {
    const start = (importPage - 1) * importPageSize;
    return filteredImportItems.slice(start, start + importPageSize);
  }, [filteredImportItems, importPage, importPageSize]);

  const doRun = async () => {
    await saveConfig();
    modal.confirm({
      title: '确认执行通讯录同步？',
      content: '同步会创建或更新部门与用户，并按配置禁用远端缺失的已同步用户。',
      okText: '执行同步',
      onOk: async () => {
        setSyncing('run');
        try {
          const r = await directorySyncApi.run();
          setSummaryDetailType(null);
          setSummary(r);
          setSummaryOpen(true);
          setLogs(await directorySyncApi.logs());
          message.success('同步完成');
        } finally {
          setSyncing(null);
        }
      },
    });
  };

  // 用户导入：按勾选的 external_id 列表导入；空数组表示导入全部待同步用户。
  const doImportUsers = async (ids: string[]) => {
    const distribution = importSelectionSummary(ids);
    modal.confirm({
      title: ids.length === 0 ? '确认导入全部待同步用户？' : `确认导入选中的 ${ids.length} 位用户？`,
      content: (
        <div>
          <div>将创建或更新这些用户并按其部门匹配落库；未勾选的用户不会被处理、也不会被禁用。</div>
          {distribution ? <div style={{ marginTop: 8 }}><b>本次部门分布：</b>{distribution}</div> : null}
          {ids.length > 0 && selectedHiddenCount > 0 ? (
            <Alert
              type="warning"
              showIcon
              style={{ marginTop: 10 }}
              message={`当前筛选之外还有 ${selectedHiddenCount} 位已勾选用户，也会一并导入`}
            />
          ) : null}
        </div>
      ),
      okText: '导入',
      onOk: async () => {
        setSyncing('import');
        try {
          const groupIds = defaultGroupIds;
          const r = await directorySyncApi.importUsers({ external_ids: ids, group_ids: groupIds });
          setSummaryDetailType(null);
          setSummary(r);
          setSummaryOpen(true);
          setLogs(await directorySyncApi.logs());
          setImportOpen(false);
          setSelectedRowKeys([]);
          if (r.user_failed > 0) {
            message.warning(r.message || `导入完成，${r.user_failed} 位用户失败`);
          } else {
            message.success('导入完成');
          }
        } finally {
          setSyncing(null);
        }
      },
    });
  };

  // 行内编辑用户名/邮箱：写回缓冲表（含 edited 标记），pull 重建时保留编辑值。
  // 若与已存在用户冲突，则弹出选择框（关联 / 重命名 / 取消），不静默加后缀。
  const saveEdit = async (record: UserImportPreviewItem) => {
    const val = editValue.trim();
    const field = editField;
    const label = field === 'email' ? '邮箱' : '用户名';
    if (!val) {
      message.warning(`${label}不能为空`);
      return;
    }
    setEditSaving(true);
    try {
      const result = await directorySyncApi.editField(record.external_id, field, val);
      setEditingKey(null);
      if (result.conflict) {
        setConflictRecord(record);
        setConflictField(field);
        setConflictInfo(result.conflict);
        setConflictOpen(true);
        return;
      }
      const newValue = field === 'email' ? result.email : result.username;
      setImportPreview((prev) =>
        prev
          ? {
              ...prev,
              users: prev.users.map((u) =>
                u.external_id === record.external_id
                  ? { ...u, [field]: newValue }
                  : u,
              ),
            }
          : prev,
      );
      if (newValue && newValue.toLowerCase() !== val.toLowerCase()) {
        message.warning(`${label}「${val}」不可用，已自动调整为「${newValue}」`);
      } else {
        message.success(`已修改${label}`);
      }
    } catch (e: any) {
      message.error(e?.message || `修改${label}失败`);
    } finally {
      setEditSaving(false);
    }
  };

  // 冲突处理：link=关联到已有用户（建立绑定，导入时更新而非新建）；rename=重命名加序号。
  const doResolveConflict = async (action: 'link' | 'rename') => {
    if (!conflictRecord || !conflictInfo) return;
    const field = conflictField;
    setConflictSaving(true);
    try {
      const res = await directorySyncApi.resolveConflict({
        external_id: conflictRecord.external_id,
        field,
        action,
        conflict_user_id: conflictInfo.user_id,
        username: field === 'username' ? conflictInfo.username : undefined,
      });
      const finalValue = field === 'email' ? res.email : res.username;
      setImportPreview((prev) =>
        prev
          ? {
              ...prev,
              users: prev.users.map((u) =>
                u.external_id === conflictRecord.external_id
                  ? { ...u, [field]: finalValue, exists: action === 'link' ? true : u.exists }
                  : u,
              ),
            }
          : prev,
      );
      setConflictOpen(false);
      setConflictRecord(null);
      setConflictInfo(null);
      if (action === 'link') {
        message.success('已关联到已有用户：导入时将更新该用户，不再新建');
      } else {
        message.success(`已重命名为「${finalValue}」`);
      }
    } catch (e: any) {
      message.error(e?.message || '处理失败');
    } finally {
      setConflictSaving(false);
    }
  };

  const closeConflict = () => {
    setConflictOpen(false);
    setConflictRecord(null);
    setConflictInfo(null);
  };

  const saveMapping = async () => {
    await saveConfig([...CONNECTION_FIELDS, 'field_mapping']);
    setMappingOpen(false);
  };

  // 打开「同步日志」时重新拉取：旧实现只用页面加载时的快照，
  // 刚跑完的同步（尤其失败的）在弹窗里看不到，等于白跑一趟。
  const openLogs = async () => {
    setLogsOpen(true);
    try {
      setLogs(await directorySyncApi.logs());
    } catch {
      // 拉取失败就继续展示已有数据，不打断用户
    }
  };

  // 同步用户（仅拉取）：拉取远端通讯录 → 写入缓冲表 → 刷新下方预览；不创建/修改/禁用任何用户。
  // 真正建号由「导入选中/导入全部」负责（区别于「用户导入」按钮本身，它只读缓冲表、不触发同步）。
  const doSyncUsers = async () => {
    modal.confirm({
      title: '仅拉取同步数据？',
      content:
        '将拉取远端通讯录并写入缓冲表、刷新下方可导入的通讯录列表（仅同步数据，不创建/修改/禁用任何用户）。如需创建用户，请在列表中选择后点击「导入选中」或「导入全部」。',
      okText: '同步用户',
      onOk: async () => {
        setSyncing('sync');
        try {
          await directorySyncApi.pull();
          // 同步用户仅拉取，不弹结果汇总窗（汇总留给「导入选中/导入全部」触发）
          setLogs(await directorySyncApi.logs());
          message.success('拉取完成，已刷新可导入的通讯录');
          // 拉取后刷新弹窗里的缓冲预览，展示本次结果（保留已有列表，弹框不闪）
          await loadImportPreview(true);
        } catch (e: any) {
          message.error(e?.message || '拉取失败');
        } finally {
          setSyncing(null);
        }
      },
    });
  };

  const openMatchModal = () => {
    const draft: Record<string, { include: boolean; local_id: string }> = {};
    const pending: Record<string, PendingDept> = {};
    const prev = new Map(departmentMappings.map((m) => [m.remote_path, m]));
    // 同一 (名, 上级) 的待创建部门去重为同一临时 ID，便于父子远端部门共用
    const ensurePending = (name: string, parent?: string): string => {
      const key = `${parent || 'root'}::${name}`;
      if (pending[key]) return pending[key].id;
      const id = `pending-${Math.random().toString(36).slice(2, 10)}`;
      pending[key] = { key, id, name, parent_id: parent };
      return id;
    };
    flattenRemoteDepts(scopedRemoteDepartments).forEach((d) => {
      const existing = prev.get(d.path);
      if (existing && existing.create_local && existing.new_dept_name) {
        // 已登记的待创建部门：重建为下拉可选项
        const pid = ensurePending(existing.new_dept_name, existing.new_dept_parent_id || undefined);
        draft[d.path] = { include: existing.include, local_id: pid };
      } else if (existing) {
        draft[d.path] = { include: existing.include, local_id: existing.local_department_id };
      } else {
        const guess = findLocalDeptByName(localDepartments, d.name);
        draft[d.path] = { include: !!guess, local_id: guess };
      }
    });
    setPendingDepts(pending);
    setMappingDraft(draft);
    // 默认展开第一级，避免全部展开太乱；其余由用户自行点开
    setExpandedPaths(new Set(scopedRemoteDepartments.map((d) => d.path)));
    setMatchOpen(true);
  };

  const saveMatchModal = async () => {
    const all: DepartmentMapping[] = flattenRemoteDepts(scopedRemoteDepartments).map((d) => {
      const row = mappingDraft[d.path] || { include: false, local_id: '' };
      const include = !!row.include && !!row.local_id;
      const base: DepartmentMapping = {
        remote_external_id: d.external_id,
        remote_path: d.path,
        remote_name: d.name,
        local_department_id: row.local_id || '',
        include,
      };
      // 映射到「待创建部门」：序列化为 create_local，真正建库推迟到立即同步且有用户时
      if (row.local_id && row.local_id.startsWith('pending-')) {
        const pd = Object.values(pendingDepts).find((p) => p.id === row.local_id);
        if (pd) {
          return {
            ...base,
            local_department_id: '',
            create_local: true,
            new_dept_name: pd.name,
            new_dept_parent_id: pd.parent_id || '',
          };
        }
      }
      return base;
    });
    setSaving(true);
    try {
      const values = form.getFieldsValue(true) as DirectorySyncConfig;
      const payload = buildSavePayload(values);
      payload.mapping_mode = true;
      payload.department_mappings = all;
      const saved = await directorySyncApi.saveConfig(payload);
      form.setFieldsValue({
        ...saved,
        api_key: '',
        field_mapping: { ...defaultMapping, ...saved.field_mapping },
      });
      setDefaultGroupIds(saved.default_group_ids || []);
      setMappingMode(true);
      setDepartmentMappings(saved.department_mappings || all);
      message.success('已保存部门匹配');
      setMatchOpen(false);
    } catch (e: any) {
      message.error(e?.message || '保存失败');
    } finally {
      setSaving(false);
    }
  };

  const resetSyncedDepartments = () => {
    Modal.confirm({
      title: '清理同步组织并重新映射？',
      content: '将删除当前同步源自动创建的本地组织及旧绑定；其中的用户会先移到挂载组织。手工创建的组织和用户不会被删除。完成后请重新选择映射并点击“同步用户”。',
      okText: '确认清理',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        const result = await directorySyncApi.resetDepartments();
        setDepartmentMappings([]);
        setMappingDraft({});
        setPendingDepts({});
        setMatchOpen(false);
        await load();
        message.success(`已清理 ${result.departments_deleted} 个同步组织、${result.bindings_deleted} 条旧绑定，${result.users_moved} 个用户已移至挂载组织`);
      },
    });
  };

  // 部门匹配弹窗：远端部门树相关
  const scopedRemoteDepartments = useMemo(
    () => filterRemoteDeptTree(remoteDepartments, selectedDepartmentPaths),
    [remoteDepartments, selectedDepartmentPaths],
  );
  const allRemoteFlat = useMemo(() => flattenRemoteDepts(scopedRemoteDepartments), [scopedRemoteDepartments]);

  const toggleExpand = (path: string) => {
    setExpandedPaths((prev) => {
      const next = new Set(prev);
      if (next.has(path)) next.delete(path);
      else next.add(path);
      return next;
    });
  };

  const setDraftBatch = (updates: Record<string, Partial<{ include: boolean; local_id: string }>>) => {
    setMappingDraft((prev) => {
      const next = { ...prev };
      for (const [path, patch] of Object.entries(updates)) {
        next[path] = { ...(prev[path] || { include: false, local_id: '' }), ...patch };
      }
      return next;
    });
  };

  const descendantPaths = (parentPath: string) =>
    allRemoteFlat.filter((d) => d.path !== parentPath && d.path.startsWith(parentPath + '/')).map((d) => d.path);

  const handleIncludeChange = (path: string, include: boolean) => {
    // 只登记当前根部门的挂载位置；子部门由后端按企微路径自动创建。
    setDraftBatch({ [path]: { include } });
  };

  const handleLocalChange = (path: string, local_id: string) => {
    setDraftBatch({ [path]: { local_id } });
  };

  const renderRemoteTree = (nodes: DirectoryDepartment[], depth = 0) => {
    return nodes.map((d) => {
      const row = mappingDraft[d.path] || { include: false, local_id: '' };
      const hasChildren = !!d.children?.length;
      const expanded = expandedPaths.has(d.path);
      return (
        <div key={d.path}>
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 8,
              padding: '10px 12px',
              borderBottom: '1px solid #f5f5f5',
              paddingLeft: 12 + depth * 18,
            }}
          >
            <div
              style={{
                width: 18,
                flex: '0 0 auto',
                cursor: hasChildren ? 'pointer' : 'default',
                color: hasChildren ? '#64748b' : 'transparent',
                textAlign: 'center',
                fontSize: 12,
              }}
              onClick={() => hasChildren && toggleExpand(d.path)}
            >
              {hasChildren ? (expanded ? '▼' : '▶') : ''}
            </div>
            <div style={{ flex: 1, minWidth: 0 }}>
              <div style={{ fontWeight: 500, whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                {d.name}
              </div>
              <div style={{ fontSize: 12, color: '#94a3b8', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                {d.path}
              </div>
            </div>
            <Switch
              checked={row.include}
              size="small"
              onChange={(v) => handleIncludeChange(d.path, v)}
            />
            <TreeSelect
              style={{ width: 240, flex: '0 0 auto' }}
              allowClear
              showSearch
              treeNodeFilterProp="title"
              placeholder="映射到本地部门（下拉底部可新建）"
              treeData={combinedLocalTree}
              value={row.local_id || undefined}
              disabled={!row.include}
              onSearch={(v) => setCreateSearch(v)}
              onChange={(v) => handleLocalChange(d.path, v || '')}
              dropdownRender={(menu) => (
                <>
                  {menu}
                  <div
                    style={{
                      borderTop: '1px solid #f0f0f0',
                      padding: '8px 12px',
                      color: '#1677ff',
                      cursor: 'pointer',
                      fontSize: 13,
                    }}
                    onClick={() => openCreate(d.path)}
                  >
                    ＋ 新建本地部门…
                  </div>
                </>
              )}
            />
          </div>
          {hasChildren && expanded && renderRemoteTree(d.children!, depth + 1)}
        </div>
      );
    });
  };

  const reloadLocalDepts = async () => {
    try {
      const depts = await orgApi.tree();
      setLocalDepartments(depts);
    } catch {
      /* 忽略：不影响匹配弹窗其余功能 */
    }
  };

  const openCreate = (path: string) => {
    const node = allRemoteFlat.find((d) => d.path === path);
    setCreateForPath(path);
    setCreateName(createSearch.trim() || node?.name || '');
    // 手动映射时新建的北区/南区默认挂在页面上选定的本地根组织下，
    // 避免因每次忘记选“上级部门”而把整棵子树建到根目录。
    setCreateParent(form.getFieldValue('mount_department_id') || undefined);
    setCreateSearch('');
    setCreateOpen(true);
  };

  const doCreateDepartment = async () => {
    if (!createForPath) return;
    const name = createName.trim();
    if (!name) {
      message.warning('请输入部门名称');
      return;
    }
    setCreating(true);
    try {
      // 不直接创建：登记为「待创建部门」，真正建库推迟到立即同步且该部门下有用户时
      const parent = createParent || undefined;
      const key = `${parent || 'root'}::${name}`;
      let pd = pendingDepts[key];
      if (!pd) {
        pd = { key, id: `pending-${Math.random().toString(36).slice(2, 10)}`, name, parent_id: parent };
        setPendingDepts((prev) => ({ ...prev, [key]: pd! }));
      }
      setMappingDraft((prev) => {
        const next = { ...prev };
        next[createForPath] = { include: true, local_id: pd!.id };
        for (const childPath of descendantPaths(createForPath)) {
          const child = next[childPath] || { include: false, local_id: '' };
          if (child.include) next[childPath] = { ...child, local_id: pd!.id };
        }
        return next;
      });
      message.success(`已登记待创建部门「${name}」：立即同步且该部门下有用户时才会真正创建`);
      setCreateOpen(false);
    } catch (e: any) {
      message.error(e?.message || '操作失败');
    } finally {
      setCreating(false);
    }
  };

  if (loading) {
    return <Card><div style={{ minHeight: 360 }} /></Card>;
  }

  return (
    <Form form={form} layout="vertical" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      {/* 连接配置 */}
      <div style={cardStyle}>
        <SectionHead title="连接配置" />
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(2, minmax(0, 1fr))', columnGap: 32 }}>
          <Form.Item label="启用同步" name="enabled" valuePropName="checked">
            <Switch checkedChildren="启用" unCheckedChildren="禁用" />
          </Form.Item>
          <Form.Item
            label="平台类型"
            name="platform_type"
            tooltip="选择「企业微信通讯录」可直接使用企业微信配置同步通讯录，无需填写第三方平台地址与 API Key；「考勤系统 (Attendance 桥接)」需配置第三方平台地址与 API Key。"
          >
            <Select
              options={[
                { label: '企业微信通讯录', value: 'wecom' },
                { label: '考勤系统 (Attendance 桥接)', value: 'wecom_attendance' },
              ]}
            />
          </Form.Item>
          {platformType !== 'wecom' && (
            <Form.Item label="第三方平台地址" name="base_url" rules={[{ required: true, message: '请输入第三方平台地址' }]}>
              <Input placeholder="https://north-maxkb2.fit2cloud.cn:8666/attendance" />
            </Form.Item>
          )}
          {platformType !== 'wecom' && (
            <Form.Item
              label="API Key"
              name="api_key"
              rules={[({ getFieldValue: gfv }) => ({
                required: gfv('platform_type') === 'wecom_attendance' && !gfv('api_key_set'),
                message: '请填写 API Key（首次配置必填）',
              })]}
            >
              <Input.Password visibilityToggle={false} placeholder="从第三方平台复制填入；修改时填写新值，否则留空" autoComplete="new-password" />
            </Form.Item>
          )}
          <Form.Item label="用户名策略" name="username_strategy">
            <Select
              options={[
                { label: '智能生成：大小写转小写，数字 ID 转姓名拼音', value: 'smart_pinyin' },
                { label: '始终使用姓名拼音', value: 'pinyin' },
                { label: '使用来源账号小写', value: 'source_lower' },
              ]}
            />
          </Form.Item>
          <Form.Item
            label="邮箱策略"
            name="email_strategy"
            tooltip="填写邮箱的后缀生成规则；配合下方邮件后缀使用。"
            extra="企业微信新版本，用户手机号、邮箱等敏感字段默认不会在同步结果中返回，所以无法获取到用户名，需手动设置策略进行调整。"
          >
            <Select
              options={[
                { label: '跟随远端邮箱（默认，不生成）', value: '' },
                { label: '名字.姓氏@域名', value: 'given_surname' },
                { label: '姓名@域名', value: 'fullname' },
              ]}
            />
          </Form.Item>
        </div>
        <div style={{ marginTop: 12, display: 'flex', alignItems: 'flex-start', gap: 32, flexWrap: 'wrap' }}>
          <Form.Item
            label="邮件后缀"
            name="email_domain"
            style={{ marginBottom: 0, flex: '1 1 220px', maxWidth: 'calc((100% - 32px) / 2)' }}
            tooltip="配合上方邮箱策略使用，例如 oneauth.com。远端无邮箱的用户将按策略生成 本地名@该后缀 的邮箱。"
            rules={[({ getFieldValue: gfv }) => ({
              required: gfv('email_strategy') !== '' && !gfv('email_domain'),
              message: '启用邮箱策略后请填写邮件后缀',
            })]}
          >
            <Input placeholder="oneauth.com" style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item
            label="远端缺失用户"
            name="deactivate_missing"
            valuePropName="checked"
            style={{ marginBottom: 0 }}
          >
            <Switch checkedChildren="自动禁用" unCheckedChildren="保留" />
          </Form.Item>
          <Form.Item
            label="手动部门匹配"
            tooltip="开启后，同步不再自动创建部门，也不会修改你已有的本地部门；改为由你手动把远端部门一对一映射到本地部门，仅同步已勾选的部门。"
            style={{ marginBottom: 0 }}
          >
            <Switch
              checked={mappingMode}
              checkedChildren="已开启（不自动建部门）"
              unCheckedChildren="关闭（按路径自动建部门）"
              onChange={(v) => setMappingMode(v)}
            />
          </Form.Item>
        </div>
        {(
          <div style={{ marginTop: 16, padding: '14px 16px', border: '1px solid #e2e8f0', borderRadius: 8, background: '#f8fafc' }}>
            <div style={{ fontWeight: 600, marginBottom: 12 }}>{mappingMode ? '手动组织映射范围' : '自动组织同步'}</div>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(2, minmax(0, 1fr))', gap: '0 24px' }}>
              <Form.Item
                style={{ minWidth: 0, marginBottom: 0 }}
                label="企微同步范围"
                name="selected_department_paths"
                tooltip="可多选。选中某个部门后自动包含它的全部子部门和用户；不选表示同步应用可见范围全部组织。"
                extra={
                  remoteDepartments.length === 0 && selectedDepartmentPaths.length > 0
                    ? `已保存 ${selectedDepartmentPaths.length} 个部门路径，点「拉取远端部门」后这里会显示部门名称。`
                    : undefined
                }
              >
                <TreeSelect
                  treeData={deptTreeData(remoteDepartments)}
                  treeCheckable
                  showCheckedStrategy={TreeSelect.SHOW_PARENT}
                  showSearch
                  treeNodeFilterProp="title"
                  allowClear
                  maxTagCount="responsive"
                  maxTagPlaceholder={(omitted) => `+${omitted.length}`}
                  tagRender={scopeTagRender}
                  placeholder={remoteDepartments.length ? '选择部门，可多选' : '请先点击拉取远端部门'}
                  disabled={remoteDepartments.length === 0}
                  listHeight={320}
                  treeNodeLabelProp="title"
                  style={{ width: '100%' }}
                />
              </Form.Item>
              <Form.Item
                style={{ minWidth: 0 }}
                label={mappingMode ? '手动映射默认上级组织' : 'OneAuth 挂载组织'}
                name="mount_department_id"
                tooltip={mappingMode
                  ? '新建北区/南区等映射锚点时，默认挂在该组织下；子部门再按企微层级自动创建。'
                  : '只选一个本地挂载根。前面选中的北区、综合部等会自动创建在该组织下。'}
              >
                <TreeSelect
                  treeData={localTree}
                  showSearch
                  treeNodeFilterProp="title"
                  allowClear
                  placeholder="选择 FIT2CLOUD 等首级组织"
                  style={{ width: '100%' }}
                />
              </Form.Item>
              <Form.Item
                label="去除远端路径前缀"
                name="strip_prefix"
                tooltip="一般填企微公司根路径（如 /FIT2CLOUD），同步时把它裁掉，避免在 OneAuth 下再重复一层公司名。注意不要填成某个具体的业务部门（如 /南区），否则该部门会被整条裁掉、一个人都同步不过来。"
              >
                <Input placeholder="/FIT2CLOUD" />
              </Form.Item>
            </div>
            <div style={{ color: '#64748b', fontSize: 12 }}>
              {mappingMode
                ? '部门匹配弹窗只展示上面选中的企微范围及其子部门，并加载当前 OneAuth 组织供逐项选择。'
                : '自动模式只需选一个挂载根：例如选择 FIT2CLOUD，将生成 FIT2CLOUD/北区、FIT2CLOUD/综合部及完整子部门树。'}
            </div>
          </div>
        )}
        <Space style={{ marginTop: 12 }} wrap>
          <Button type="primary" ghost loading={savingConn} onClick={saveConnection}>
            保存连接
          </Button>
          <Button icon={<ApiOutlined />} loading={testing} onClick={testConnection}>
            测试连接
          </Button>
          <Button icon={<ApartmentOutlined />} loading={loadingRemote} onClick={loadRemoteDepartments}>
            拉取远端部门
          </Button>
          <Button
            danger
            icon={<PlayCircleOutlined />}
            loading={syncing === 'run'}
            onClick={doRun}
          >
            执行同步
          </Button>
        </Space>
      </div>

      <Modal
        title="用户导入"
        open={importOpen}
        width={1040}
        footer={
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <Space>
              <Button type="primary" icon={<SyncOutlined />} loading={syncing === 'sync'} onClick={doSyncUsers}>
                同步用户
              </Button>
              <span style={{ fontSize: 13, color: '#475569', whiteSpace: 'nowrap' }}>默认用户组：</span>
              <Select
                mode="multiple"
                allowClear
                placeholder={userGroups.length ? '未选择则不加入任何用户组' : '暂无用户组'}
                options={userGroups.map((g) => ({ label: g.name, value: g.id }))}
                showSearch
                optionFilterProp="label"
                value={defaultGroupIds}
                onChange={async (v) => {
                  setDefaultGroupIds(v);
                  form.setFieldsValue({ default_group_ids: v });
                  await saveConfig(['default_group_ids'], true);
                }}
                style={{ width: 280 }}
              />
            </Space>
            <Space>
              <Button onClick={() => setImportOpen(false)}>取消</Button>
              <Button
                disabled={selectedRowKeys.length === 0}
                loading={syncing === 'import'}
                onClick={() => doImportUsers(selectedRowKeys)}
              >
                导入选中（{selectedRowKeys.length}）
              </Button>
              <Button
                type="primary"
                disabled={!importPreview || importLoading}
                loading={syncing === 'import'}
                onClick={() => doImportUsers([])}
              >
                导入全部
              </Button>
            </Space>
          </div>
        }
        onCancel={() => setImportOpen(false)}
      >
        {!importPreview && (
          <div style={{ padding: '64px 0', textAlign: 'center' }}>
            <Spin />
            <div style={{ marginTop: 14, fontSize: 13, color: '#64748b' }}>
              {importLoading ? '正在读取待导入用户…' : '暂无预览数据'}
            </div>
          </div>
        )}
        {importPreview && (
          <>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, marginBottom: 8 }}>
              <div style={{ fontSize: 13, color: '#475569' }}>
                同步时间：<b>{importPreview.sync_at || '—'}</b>，共 <b>{importPreview.total}</b> 位用户待导入
                <span style={{ color: '#64748b', marginLeft: 12 }}>已选 {selectedRowKeys.length} 位</span>
                {importPreview.total === 0 && (
                  <span style={{ color: '#94a3b8', marginLeft: 8 }}>
                    （尚无缓冲数据，请先点击左上角「同步用户」拉取远端通讯录）
                  </span>
                )}
              </div>
              <Space wrap style={{ justifyContent: 'flex-end' }}>
                <Select
                  allowClear
                  showSearch
                  optionFilterProp="label"
                  placeholder="按远端部门筛选"
                  options={importDepartmentOptions}
                  value={importDepartment}
                  onChange={(value) => {
                    setImportDepartment(value);
                    setImportPage(1);
                  }}
                  style={{ width: 260 }}
                />
                <Input.Search
                  placeholder="搜索用户名 / 姓名 / 邮箱"
                  allowClear
                  value={importKeyword}
                  onChange={(e) => {
                    setImportKeyword(e.target.value);
                    setImportPage(1);
                  }}
                  onSearch={(v) => {
                    setImportKeyword(v);
                    setImportPage(1);
                  }}
                  style={{ width: 260 }}
                />
              </Space>
            </div>
            <Alert
              type="info"
              showIcon
              style={{ marginBottom: 10 }}
              message={
                <span>
                  新建账号默认密码：<b style={{ fontFamily: 'monospace' }}>{importPreview.default_password || '未配置'}</b>
                  <span style={{ color: '#64748b', marginLeft: 8 }}>已存在账号不会被重置密码</span>
                </span>
              }
            />
            <Space wrap style={{ marginBottom: 8 }}>
              <Button size="small" onClick={selectFilteredUsers} disabled={filteredImportItems.length === 0}>
                仅选当前筛选（{filteredImportItems.length}）
              </Button>
              <Button size="small" onClick={appendFilteredUsers} disabled={filteredImportItems.length === 0}>
                追加当前筛选
              </Button>
              <Button size="small" onClick={unselectFilteredUsers} disabled={filteredImportItems.length === 0}>
                取消当前筛选
              </Button>
              <Button size="small" danger onClick={() => setSelectedRowKeys([])} disabled={selectedRowKeys.length === 0}>
                清空全部选择
              </Button>
              <span style={{ color: '#64748b', fontSize: 12 }}>选择父部门时包含其子部门用户</span>
            </Space>
            {selectedRowKeys.length > 0 ? (
              <Alert
                type={selectedHiddenCount > 0 ? 'warning' : 'info'}
                showIcon
                style={{ marginBottom: 10 }}
                message={
                  selectedHiddenCount > 0
                    ? `共选 ${selectedRowKeys.length} 位：当前筛选 ${selectedCurrentCount} 位，其他筛选中隐藏 ${selectedHiddenCount} 位`
                    : `当前已选择 ${selectedCurrentCount} 位用户`
                }
              />
            ) : null}
            {importLoading && importProgress < 100 && (
              <div style={{ marginBottom: 12 }}>
                <Progress percent={importProgress} status="active" showInfo={false} />
                <div style={{ fontSize: 12, color: '#94a3b8', textAlign: 'center' }}>正在从远端拉取用户…</div>
              </div>
            )}
            <Table
              rowKey="external_id"
              loading={importLoading}
              dataSource={importPageItems}
              pagination={false}
              scroll={{ y: 380 }}
              rowSelection={{
                selectedRowKeys,
                onChange: (keys) => setSelectedRowKeys(keys as string[]),
                preserveSelectedRowKeys: true,
              }}
              columns={[
                {
                  title: '用户名',
                  dataIndex: 'username',
                  width: 160,
                  render: (v: string, record: UserImportPreviewItem) => {
                    if (editingKey === record.external_id && editField === 'username') {
                      return (
                        <Input
                          size="small"
                          autoFocus
                          value={editValue}
                          onChange={(e) => setEditValue(e.target.value)}
                          onPressEnter={() => saveEdit(record)}
                          style={{ width: 150 }}
                          suffix={
                            <Space size={4} style={{ color: '#94a3b8' }}>
                              <Button type="link" size="small" loading={editSaving} onClick={() => saveEdit(record)}>
                                保存
                              </Button>
                              <Button type="link" size="small" onClick={() => setEditingKey(null)}>
                                取消
                              </Button>
                            </Space>
                          }
                        />
                      );
                    }
                    return (
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, maxWidth: '100%' }}>
                        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {v || '-'}
                        </span>
                        <Button
                          type="text"
                          size="small"
                          icon={<EditOutlined />}
                          onClick={() => {
                            setEditingKey(record.external_id);
                            setEditField('username');
                            setEditValue(v);
                          }}
                        />
                      </span>
                    );
                  },
                },
                { title: '名称', dataIndex: 'name', width: 120, ellipsis: true },
                {
                  title: '源用户名',
                  dataIndex: 'source_username',
                  width: 150,
                  ellipsis: true,
                  render: (v: string) => (
                    <Tooltip title={v ? `第三方平台原始账号：${v}` : undefined}>
                      <span style={{ fontSize: 12, color: '#64748b' }}>{v || '-'}</span>
                    </Tooltip>
                  ),
                },
                {
                  title: '邮箱',
                  dataIndex: 'email',
                  width: 180,
                  render: (v: string, record: UserImportPreviewItem) => {
                    if (editingKey === record.external_id && editField === 'email') {
                      return (
                        <Input
                          size="small"
                          autoFocus
                          value={editValue}
                          onChange={(e) => setEditValue(e.target.value)}
                          onPressEnter={() => saveEdit(record)}
                          style={{ width: 170 }}
                          suffix={
                            <Space size={4} style={{ color: '#94a3b8' }}>
                              <Button type="link" size="small" loading={editSaving} onClick={() => saveEdit(record)}>
                                保存
                              </Button>
                              <Button type="link" size="small" onClick={() => setEditingKey(null)}>
                                取消
                              </Button>
                            </Space>
                          }
                        />
                      );
                    }
                    return (
                      <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, maxWidth: '100%' }}>
                        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {v || '-'}
                        </span>
                        <Button
                          type="text"
                          size="small"
                          icon={<EditOutlined />}
                          onClick={() => {
                            setEditingKey(record.external_id);
                            setEditField('email');
                            setEditValue(v);
                          }}
                        />
                      </span>
                    );
                  },
                },
                {
                  title: '部门（落库）',
                  dataIndex: 'department',
                  width: 320,
                  ellipsis: true,
                  render: (dept: string, record: any) => {
                    const src = (record.groups || []).join('、');
                    const text = dept || '-';
                    return (
                      <Tooltip title={<><div>落库路径：{text}</div>{src ? <div>源部门：{src}</div> : null}</>}>
                        <span style={{ fontSize: 12, color: '#475569' }}>{text}</span>
                      </Tooltip>
                    );
                  },
                },
                {
                  title: '已存在',
                  dataIndex: 'exists',
                  width: 90,
                  render: (v) => (v ? <Tag color="success">是</Tag> : <Tag>否</Tag>),
                },
              ]}
            />
            <div style={{ display: 'flex', justifyContent: 'flex-end', marginTop: 12 }}>
              <Pagination
                current={importPage}
                pageSize={importPageSize}
                total={filteredImportItems.length}
                showSizeChanger
                pageSizeOptions={[10, 15, 30, 50]}
                onChange={(p, ps) => {
                  setImportPage(p);
                  if (ps !== importPageSize) setImportPageSize(ps);
                }}
              />
            </div>
          </>
        )}
      </Modal>

      <Modal
        title={summary?.dry_run ? '预览结果' : '同步结果'}
        open={summaryOpen && !!summary}
        width={680}
        footer={[
          <Button key="close" onClick={() => setSummaryOpen(false)}>
            关闭
          </Button>,
        ]}
        onCancel={() => setSummaryOpen(false)}
      >
        {summary && (
          <>
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, minmax(0, 1fr))', gap: 16 }}>
              <Statistic title="新增部门" value={summary.department_created} />
              <Statistic title="匹配部门" value={summary.department_matched} />
              <Statistic title="新增用户" value={summary.user_created} />
              <Statistic title="更新用户" value={summary.user_updated} />
              <Statistic
                title="禁用用户"
                value={summary.user_disabled}
                formatter={(value) => summary.user_disabled > 0
                  ? <Button type="link" style={{ padding: 0, height: 'auto', fontSize: 24 }} onClick={() => setSummaryDetailType('disabled')}>{value}</Button>
                  : value}
              />
              <Statistic
                title="失败用户"
                value={summary.user_failed || 0}
                valueStyle={summary.user_failed ? { color: '#cf1322' } : undefined}
                formatter={(value) => summary.user_failed > 0
                  ? <Button danger type="link" style={{ padding: 0, height: 'auto', fontSize: 24 }} onClick={() => setSummaryDetailType('failed')}>{value}</Button>
                  : value}
              />
              <Statistic
                title="跳过用户"
                value={summary.user_skipped}
                formatter={(value) => summary.user_skipped > 0
                  ? <Button type="link" style={{ padding: 0, height: 'auto', fontSize: 24 }} onClick={() => setSummaryDetailType('skipped')}>{value}</Button>
                  : value}
              />
            </div>
            {summaryDetailType ? (
              <Card
                size="small"
                style={{ marginTop: 16 }}
                title={summaryDetailType === 'failed' ? '失败用户及原因' : summaryDetailType === 'disabled' ? '禁用用户及原因' : '跳过用户及原因'}
                extra={<Button type="link" onClick={() => setSummaryDetailType(null)}>收起</Button>}
              >
                <div style={{ maxHeight: 300, overflow: 'auto' }}>
                  {(summary.user_details || []).filter((item) => item.type === summaryDetailType).map((item, index) => (
                    <div key={`${item.type}-${item.external_id || item.username}-${index}`} style={{ padding: '8px 0', borderBottom: '1px solid #f1f5f9' }}>
                      <b>{item.name || item.username || item.external_id || '未知用户'}</b>
                      {item.username ? <span style={{ color: '#64748b' }}>（{item.username}）</span> : null}
                      <div style={{ color: item.type === 'failed' ? '#b42318' : '#64748b', marginTop: 2 }}>{item.reason}</div>
                    </div>
                  ))}
                  {(summary.user_details || []).filter((item) => item.type === summaryDetailType).length === 0 ? (
                    <div style={{ color: '#94a3b8' }}>本次结果没有可展示的逐用户明细。</div>
                  ) : null}
                </div>
              </Card>
            ) : null}
            {summary.mapping_preview && summary.mapping_preview.length > 0 ? (
              <div style={{ marginTop: 16 }}>
                <div style={{ marginBottom: 8, fontSize: 13, color: '#475569' }}>
                  以下为勾选部门下的全部待同步用户（未勾选部门的用户已忽略，不参与同步）：
                </div>
                <Tree
                  showLine
                  defaultExpandAll
                  treeData={toPreviewTreeData(summary.mapping_preview)}
                  style={{
                    maxHeight: 440,
                    overflow: 'auto',
                    border: '1px solid #e2e8f0',
                    borderRadius: 8,
                    padding: 8,
                  }}
                />
              </div>
            ) : summary.details?.length > 0 ? (
              <Collapse
                style={{ marginTop: 16 }}
                items={[{
                  key: 'failures',
                  label: `查看失败用户及原因（${summary.details.length}）`,
                  children: (
                    <div style={{ color: '#b42318', fontSize: 13, lineHeight: 1.8, maxHeight: 320, overflow: 'auto' }}>
                      {summary.details.map((d) => <div key={d}>{d}</div>)}
                    </div>
                  ),
                }]}
              />
            ) : null}
          </>
        )}
      </Modal>

      <div style={footerStyle}>
        <Button icon={<ReloadOutlined />} onClick={load}>
          刷新
        </Button>
        <Space wrap>
          <Button icon={<ApartmentOutlined />} onClick={openMatchModal} disabled={remoteDepartments.length === 0}>
            部门匹配（{matchedCount}）
          </Button>
          <Button icon={<TeamOutlined />} onClick={() => setGroupRuleOpen(true)}>
            用户组分配（{groupRules.filter((r) => r.remote_paths?.length > 0 && r.group_ids.length > 0).length}）
          </Button>
          <Button icon={<EditOutlined />} onClick={() => setMappingOpen(true)}>
            字段映射
          </Button>
          <Button icon={<HistoryOutlined />} onClick={openLogs}>
            同步日志
          </Button>
          <Button icon={<PlayCircleOutlined />} onClick={doPreview}>
            用户导入
          </Button>
        </Space>
      </div>

      {/* 用户组分配弹窗：按远端部门路径把用户自动加入对应用户组 */}
      <Modal
        title="按部门分配用户组"
        open={groupRuleOpen}
        width={920}
        onCancel={() => setGroupRuleOpen(false)}
        onOk={saveGroupRules}
        okText="保存规则"
        cancelText="取消"
        confirmLoading={savingGroupRules}
      >
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          message="同步时按用户「最终挂载的部门」自动加组"
          description={
            <div style={{ fontSize: 12, lineHeight: 1.7 }}>
              左侧可直接选择多个企微部门，右侧选择要加入的用户组。范围选「含子部门」表示该部门及其全部下级部门都命中，
              选「仅本部门」则只匹配该部门本身；同一行内勾了多个部门时，范围对本行所有部门统一生效。<br />
              <b>规则就近生效：</b>同一个人若既命中“上级部门（含子部门）”又命中“更具体的下级部门”，
              只按下级那条规则加组，不会同时进上级的组。只有当某个人没被任何下级规则覆盖时，
              才落到上级部门（含子部门）那条规则。<br />
              默认用户组始终叠加生效。用户被调离部门后，同步写入的成员关系会自动退出该组；管理员在用户组页面手工添加的成员不会被同步移除。
            </div>
          }
        />
        <Table
          rowKey={(_, idx) => String(idx)}
          pagination={false}
          dataSource={groupRules}
          size="small"
          locale={{ emptyText: '还没有规则，点下方「新增一行」开始配置' }}
          columns={[
            {
              title: '企微部门（可多选）',
              width: '46%',
              render: (_, __, idx) => {
                const paths = groupRules[idx]?.remote_paths || [];
                // 选中值统一去 * 后给 TreeSelect，避免带通配符的路径在下拉里匹配不上节点。
                const bases = paths.map((p) => p.replace(/\/\*$/, ''));
                return (
                  <TreeSelect
                    multiple
                    value={bases}
                    onChange={(vals: string[]) => {
                      // 保留每条路径原有的「含子部门」标记：同一部门仍选着就沿用旧后缀，
                      // 新加的部门默认沿用本行当前的范围选择（全含子部门 / 全仅本部门）。
                      const keepSub = new Map(
                        paths.map((p) => [p.replace(/\/\*$/, ''), p.endsWith('/*')]),
                      );
                      const defaultSub = groupRuleScope(paths) === 'sub';
                      const next = (vals || [])
                        .map((v) => {
                          const base = (v || '').replace(/\/\*$/, '');
                          if (!base) return '';
                          const sub = keepSub.has(base) ? keepSub.get(base)! : defaultSub;
                          return sub ? `${base}/*` : base;
                        })
                        .filter(Boolean);
                      updateGroupRule(idx, { remote_paths: Array.from(new Set(next)) });
                    }}
                    treeData={deptTreeData(remoteDepartments)}
                    placeholder={remoteDepartments.length ? '选择企微部门，可多选' : '请先点「拉取远端部门」'}
                    disabled={remoteDepartments.length === 0}
                    showSearch
                    treeNodeFilterProp="title"
                    treeDefaultExpandAll={false}
                    allowClear
                    maxTagCount="responsive"
                    style={{ width: '100%' }}
                  />
                );
              },
            },
            {
              title: '加入用户组',
              render: (_, __, idx) => (
                <Select
                  mode="multiple"
                  allowClear
                  value={groupRules[idx]?.group_ids || []}
                  onChange={(v) => updateGroupRule(idx, { group_ids: v })}
                  options={userGroups.map((g) => ({ label: g.name, value: g.id }))}
                  placeholder={userGroups.length ? '未选择则不加入任何用户组' : '暂无用户组'}
                  showSearch
                  optionFilterProp="label"
                  style={{ width: '100%' }}
                />
              ),
            },
            {
              title: '范围',
              width: 130,
              render: (_, __, idx) => {
                const paths = groupRules[idx]?.remote_paths || [];
                const scope = groupRuleScope(paths);
                return (
                  <Select
                    // 混合状态（有的含子部门、有的仅本部门）不强行归一，显示占位，改动后统一应用到本行全部部门。
                    value={scope === 'mixed' ? undefined : scope === 'exact' ? 'exact' : 'sub'}
                    placeholder={scope === 'mixed' ? '按部门各自' : undefined}
                    onChange={(v) =>
                      updateGroupRule(idx, {
                        remote_paths: paths.map((p) => {
                          const base = p.replace(/\/\*$/, '');
                          return v === 'sub' ? `${base}/*` : base;
                        }),
                      })
                    }
                    disabled={paths.length === 0}
                    options={[
                      { label: '仅本部门', value: 'exact' },
                      { label: '含子部门', value: 'sub' },
                    ]}
                    style={{ width: '100%' }}
                  />
                );
              },
            },
            {
              title: '',
              width: 56,
              render: (_, __, idx) => (
                <Button
                  type="text"
                  danger
                  icon={<DeleteOutlined />}
                  onClick={() => setGroupRules((prev) => prev.filter((__, i) => i !== idx))}
                />
              ),
            },
          ]}
        />
        <Button
          type="dashed"
          icon={<PlusOutlined />}
          style={{ marginTop: 12, width: '100%' }}
          onClick={() => setGroupRules((prev) => [...prev, { remote_paths: [], group_ids: [] }])}
        >
          新增一行
        </Button>
        {remoteDepartments.length === 0 && (
          <div style={{ marginTop: 8, color: '#94a3b8', fontSize: 12 }}>
            提示：先点「拉取远端部门」并保存连接配置，部门下拉才会有可选内容。
          </div>
        )}
      </Modal>

      {/* 字段映射弹窗 */}
      <Modal
        title="编辑字段映射"
        open={mappingOpen}
        width={640}
        onCancel={() => setMappingOpen(false)}
        onOk={saveMapping}
        okText="保存"
        cancelText="取消"
        confirmLoading={saving}
      >
        <Table
          rowKey="key"
          pagination={false}
          dataSource={mappingRows}
          columns={[
            { title: 'OneAuth 字段', dataIndex: 'label', width: 220 },
            {
              title: '第三方字段',
              render: (_, row) => (
                <Form.Item
                  name={['field_mapping', row.key]}
                  rules={row.required ? [{ required: true, message: '请选择或输入字段' }] : undefined}
                  style={{ marginBottom: 0 }}
                >
                  <AutoComplete options={remoteFieldOptions} placeholder="选择或输入字段" />
                </Form.Item>
              ),
            },
          ]}
        />
        <div style={{ marginTop: 12, color: '#94a3b8', fontSize: 12 }}>
          修改后点击「保存」生效；留空表示使用默认映射。
        </div>
      </Modal>

      {/* 同步日志弹窗 */}
      <Modal
        title="同步日志"
        open={logsOpen}
        width={960}
        footer={[
          <Button key="close" onClick={() => setLogsOpen(false)}>
            关闭
          </Button>,
        ]}
        onCancel={() => setLogsOpen(false)}
      >
        <Table
          rowKey="id"
          dataSource={logs}
          pagination={false}
          scroll={{ y: 420 }}
          columns={[
            { title: '时间', dataIndex: 'started_at', render: (v) => (v ? new Date(v).toLocaleString('zh-CN', { hour12: false }) : '-') },
            {
              title: '触发方式',
              dataIndex: 'trigger_type',
              render: (v) => SYNC_TRIGGER_META[v as string] || '手动',
            },
            {
              title: '状态',
              dataIndex: 'status',
              render: (v) => {
                const meta = SYNC_STATUS_META[v as string];
                return <Tag color={meta?.color}>{meta?.text || v || '-'}</Tag>;
              },
            },
            { title: '模式', dataIndex: 'dry_run', render: (v) => (v ? '预览' : '正式') },
            { title: '新增部门', dataIndex: 'department_created' },
            { title: '新增用户', dataIndex: 'user_created' },
            { title: '更新用户', dataIndex: 'user_updated' },
            { title: '禁用用户', dataIndex: 'user_disabled' },
            { title: '消息', dataIndex: 'message', render: (v) => v || '-' },
          ]}
        />
      </Modal>

      {/* 部门匹配弹窗：手动把远端部门一对一映射到本地已存在的部门 */}
      <Modal
        title="部门匹配（手动映射）"
        open={matchOpen}
        width={860}
        onCancel={() => setMatchOpen(false)}
        onOk={saveMatchModal}
        okText="保存匹配"
        cancelText="取消"
        confirmLoading={saving}
        footer={(_, { OkBtn, CancelBtn }) => (
          <Space style={{ width: '100%', justifyContent: 'space-between' }}>
            <Button danger icon={<DeleteOutlined />} onClick={resetSyncedDepartments}>
              清理同步组织并重新映射
            </Button>
            <Space><CancelBtn /><OkBtn /></Space>
          </Space>
        )}
      >
        <div style={{ marginBottom: 8, color: '#64748b', fontSize: 12 }}>
          左侧为远端部门树，点击 ▶/▼ 展开或收起；勾选父部门并映射到本地部门后，其下所有子部门（小组/团队）的用户会一并同步，不需要逐一勾选。本地若无对应部门，可展开右侧「映射到本地部门」下拉框，在底部点「＋ 新建本地部门」登记为待创建部门——该部门**不会立即建库**，而是等到你点「立即同步」且确实有用户归属它时才会真正创建，避免产生空部门。
        </div>
        <div style={{ maxHeight: 440, overflowY: 'auto', border: '1px solid #f0f0f0', borderRadius: 6 }}>
          {renderRemoteTree(scopedRemoteDepartments)}
          {remoteDepartments.length === 0 && (
            <div style={{ padding: 24, textAlign: 'center', color: '#94a3b8' }}>请先拉取远端部门</div>
          )}
        </div>
      </Modal>

      {/* 新建本地部门弹窗 */}
      <Modal
        title="新建本地部门"
        open={createOpen}
        width={520}
        onCancel={() => setCreateOpen(false)}
        onOk={doCreateDepartment}
        okText="新建并映射"
        cancelText="取消"
        confirmLoading={creating}
      >
        <Form layout="vertical">
          <Form.Item label="部门名称" required>
            <Input
              value={createName}
              onChange={(e) => setCreateName(e.target.value)}
              placeholder="部门名称，默认取远端部门名"
              maxLength={50}
            />
          </Form.Item>
          <Form.Item label="上级部门（可选）" extra="不选则创建到本地部门根目录">
            <TreeSelect
              allowClear
              showSearch
              treeNodeFilterProp="title"
              placeholder="根目录"
              treeData={localTree}
              value={createParent}
              onChange={(v) => setCreateParent(v || undefined)}
            />
          </Form.Item>
          <div style={{ fontSize: 12, color: '#94a3b8' }}>
            该部门不会立即建库，仅在「立即同步」且确实有用户归属它时才真正创建；其下子部门（小组/团队）的用户会一并同步到该部门。
          </div>
        </Form>
      </Modal>

      {/* 用户名/邮箱冲突弹窗：关联已有用户 / 重命名 / 取消 */}
      <Modal
        title={conflictField === 'email' ? '邮箱冲突' : '用户名冲突'}
        open={conflictOpen}
        width={520}
        onCancel={closeConflict}
        footer={
          <Space style={{ float: 'right' }} wrap>
            <Button onClick={closeConflict}>取消</Button>
            <Button loading={conflictSaving} onClick={() => doResolveConflict('rename')}>
              重命名加序号
            </Button>
            <Button type="primary" loading={conflictSaving} onClick={() => doResolveConflict('link')}>
              关联到已有用户
            </Button>
          </Space>
        }
      >
        {conflictInfo && conflictRecord && (
          <div style={{ fontSize: 13, lineHeight: 1.9 }}>
            <div style={{ marginBottom: 8 }}>
              {conflictField === 'email' ? '邮箱' : '用户名'}「<b>{conflictField === 'email' ? conflictInfo.email : conflictInfo.username}</b>」已被现有用户占用，该远端用户可能与之是同一人：
            </div>
            <div style={{ padding: '10px 12px', background: '#f8fafc', borderRadius: 6, color: '#475569' }}>
              <div>姓名：{conflictInfo.name || '-'}</div>
              <div>登录账号：{conflictInfo.username}</div>
              <div>邮箱：{conflictInfo.email || '-'}</div>
              <div>手机：{conflictInfo.phone || '-'}</div>
            </div>
            <div style={{ marginTop: 10, color: '#64748b' }}>
              当前远端账号：{conflictRecord.name || conflictRecord.username}（{conflictRecord.external_id}）
            </div>
            <div style={{ marginTop: 8, color: '#94a3b8' }}>
              「关联」= 导入时更新该已有用户、不再新建；「重命名」= 给该远端账号追加序号新建独立账号；「取消」= 放弃本次编辑、恢复原值。
            </div>
          </div>
        )}
      </Modal>
    </Form>
  );
}
