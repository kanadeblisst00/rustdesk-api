# RustDesk API 架构与代码整理方案

基于 `master` 的 `25cc383`，数据库版本常量为 `269`。本文是实施提案，代码片段用于说明改法，未应用到运行程序。三个示例已用 `gofmt` 检查语法，省略了项目内待定义的类型和错误，未编译或运行。文中路径从仓库根目录起算，行号对应上述提交。

## 1. 建议怎么做

**保留 Go、Gin、GORM 和单进程部署。先让同一条业务规则只有一个实现，再退役旧格式。** 最值得先改的是地址簿。它同时暴露了管理端与个人端复制、权限散落、批量操作复用分页、协议格式进入业务模型四个问题。先在这里跑通重构方法，再推广到其他模块。

| 优先级 | 要解决的问题 | 完成后怎样判断有效 |
| --- | --- | --- |
| P0 | 实际路由和文档脱节，难以判定哪些接口能删 | 有一份可执行的路由和行为基线，所有差异有去向 |
| P1 | 无效计算、重复方法、未注册入口、初始化后无人读取的依赖 | 清理前后路由和响应不变，启动链不再创建闲置对象 |
| P1 | 地址簿、个人与管理端重复，批量写入受分页影响 | 权限规则只有一处，按 ID 的批处理不走列表分页，出错可回滚 |
| P2 | 登录控制器互调、包级全局变量、列表查询拼接分散 | 两套 HTTP 协议共用登录和会话实现，模块可以独立创建和测试 |
| P3 | 启动时保留历代迁移、密码和令牌旧格式、接口别名 | 新库和现有 269 库都能启动，旧数据已处置，当前客户端功能回归通过 |

### 范围与证据

- 以当前服务、管理后台、内置 Web Client、可选 Web Client 2 和当前桌面端所需的行为为保留范围。保留已有账号、绑定、会话有效期、设备归属、地址簿、共享、审计记录、配置能力及命令行操作。无须再由新版服务直接升级任意历史版本。
- 依据仓库调用图、Go 源码、路由注册、已提交的 Swagger JSON、测试源码、前端补丁与实际打包的 JS 交叉核对。图索引排除了 `resources/web/js/dist`，已直接检索其文件。管理后台来自固定上游提交加补丁，仓库不能完整证明所有调用方。没有读取线上库、调用流量或运行客户端，不能据此宣布外部入口无人使用。
- 按 Git 跟踪文件统计，排除 `docs/` 和 `*_test.go` 后有 138 个 Go 文件、14,976 行，含注释、空行、生成指令和测试辅助包。另有 27 个测试文件、3,775 行，以及 8,324 行 Swagger 生成的 Go 代码。生成物、第三方 Web 资产和测试不计入可删除量。

| 静态观察 | 结果 | 对重构的影响 |
| --- | ---: | --- |
| `http/controller/` 中直接引用 `service.AllService` | 32 个文件，303 处 | 依赖被隐藏，单个用例测试也要准备全局对象 |
| 控制器出现 `*gorm.DB` 与 `.Where(` | 17 个文件，分别 32 和 55 处 | 过滤和数据范围随 HTTP 入口变化，难以复用 |
| `admin/my/` 与上级目录的同名控制器 | 7 对，共 25 对同名方法，含 `CheckForm` | 合并业务处理，保留不同的数据范围和删除语义 |
| `service/` 中 `.Scopes(Paginate(...))` | 10 个文件，16 处 | 已有分页上限，仍重复组装统计、查询与元数据 |
| `http/controller/api/ab.go` 的 `CheckGuid` 调用 | 9 处，读 2、写 5、完全控制 2 | 适合把授权移到地址簿用例内部 |

以上是去掉整行注释和独立块注释后的静态出现次数。同名方法只是复核入口，不能据此推算可删除行数。

## 2. 目标架构和迁移边界

目前 `cmd/apimain.go:104` 的 `InitGlobal` 初始化 `global`，再由 `service/service.go:46` 的 `New` 把配置、DB、日志、JWT 和锁写入另一组包变量。`Service` 嵌入 12 个服务指针，`new(Service)` 并未构造这些对象。很多方法依靠不访问接收者字段而工作。直接给接收者加 `db` 字段会使现有调用遇到空指针。

建议采用下列依赖方向，先在现有目录内改调用关系，稳定后再按模块移动文件。用户组、成员目录、注册和账号管理归 `identity`，`device` 负责设备组。跨模块目录查询只返回对应角色可见的字段。

```text
cmd/apimain.go                       启动、重置密码命令、进程退出
    └── internal/app                 一次性构造依赖和路由，管理后台任务生命周期
          ├── http/router + middleware + controller
          │     ├── admin / admin/my     后台和个人请求、响应、国际化
          │     ├── api                  RustDesk 协议、Web Client、审计上报
          │     └── web                  静态资源、跳转与配置脚本
          ├── internal/addressbook       集合、授权、地址、标签、快照、访客分享
          ├── internal/identity          账号、密码、LDAP、OAuth、会话、登录日志
          ├── internal/device            上报、心跳、设备组、会话归属协调
          ├── internal/audit             连接及文件审计、去重与回执清理
          ├── internal/servercmd         服务器命令与传输
          └── internal/store             数据库初始化、迁移和通用分页
```

1. **先改构造。** 把 `service.New` 改成显式初始化每个服务，从 `ShareRecordService` 开始注入 `*gorm.DB`。先保留旧入口转发，已有调用全部切换后删除转发。删除未使用的 `service.Dependencies`，按实际构造参数传入 `lock.Locker` 接口值。配置改用 `viper.New()` 创建实例，保留配置文件、环境变量替换、默认值和密钥文件加载顺序。
2. **再改入口。** 由 `newRouter(deps)` 把具体服务传给路由构造函数，控制器只持有自己使用的服务。Gin 负责解析请求、提取已认证主体、映射响应。业务方法接收 `context.Context` 和明确参数，返回结果与错误。将 `UserService.CurUser(*gin.Context)` 移到 HTTP 层。CLI 的两条重置密码命令复用同一改密用例。
3. **保留事务边界。** 登录、撤销、设备上报都要协调归属。先将 `device_session.go` 与相关会话代码放在同一包。拆分后由发起操作的用例持有事务，归属协调函数接收同一个 `tx` 和有效会话判定函数。设备模块不反向查询全局用户服务。不要把这些写入拆成异步任务。
4. **最后收尾。** 提取模块后继续使用现有 `model/` 表名、索引和自定义类型。只有实际复用的查询才抽函数，无需为每张表再造接口。保留 `http/run.go` 与 `http/run_win.go` 的平台差异。新模块禁止反向导入 `http`、`global` 或旧 `service`。

## 3. 可以先清掉的冗余

建议将局部删除、服务合并和整包退役分三次审查。下面的“未见调用”仅指本仓库当前入口。导出符号若仍供仓库外的 Go 使用者调用，需纳入相同的调用方核验。

| 位置 | 具体处理 | 保留边界 |
| --- | --- | --- |
| `http/controller/admin/addressBook.go:192`、`my/addressBook.go:56` | 删除只追加、从未使用的 `abCIds` 循环 | 保留 `Preload("Collection")` 及集合名称 |
| `http/controller/admin/user.go:273` | `MyOauth` 的 `ops` 只追加不使用。用绑定记录构造 `map[string]struct{}`，再按提供方原顺序生成状态，消除双重循环 | 保持按 `op` 判断、字段和空结果序列化 |
| `http/request/admin/addressBook.go:29–81` | 抽取 `toRow(ownerID, tags)`，单条和多用户共用字段映射，标签只编码一次，返回编码错误 | 每条分配独立对象，保留多用户批量创建时清空标签并指向默认集合的规则 |
| `service/addressBook.go:49–57,84–88`、`service/tag.go:11–45` | `AddAddressBook` 与 `Create` 合并。标签 `Info` 与 `InfoById` 保留后者。移除未见调用的 `UpdateAddressBook`、`UpdateTags` 包装 | 保留私有的事务内函数及 `SyncDefaultAddressBook`，避免地址、标签各提交一次 |
| `service/oauth.go:421–433` | 合并仅调换参数顺序的 `UnBindOauthUser`、`UnBindThird`。删除未用的 `DeleteUserByUserId` 前核对删用户事务 | `service/user.go` 删除绑定使用当前事务，不能改成全局 DB |
| `service/user.go:544`、`service/oauth.go:450`、`service/ldap.go:560` | 私有的 `getUserCount`、`getScopesByOp`、`getAttrOfDn` 在库内未见调用，可首批删除 | 保留实际使用的管理员计数、`constructScopes`、LDAP 用户查询与组检查 |
| `http/middleware/jwt.go`、`cors.go`、`http/router/admin.go:43–47` | 清理未挂载的 `JwtAuth`、`Cors` 和已注释的旧配置入口 | 继续使用会话表鉴权，保留 JWT 签发、解析与独立撤销。勿因清理而开启新路由 |
| `config/oauth.go`、`config/config.go:92–123`、`config/rustdesk.go:14–16` | 四个未接入 `Config` 的提供方配置类型、注释掉的热加载、未见调用的 `ReadEnv`、两项未映射的端口字段可清理 | 保留数据库中的 OAuth 提供方配置和 `Config.Admin` 下服务器命令实际使用的端口 |
| `http/controller/admin/file.go`、`lib/upload/`、`cmd/apimain.go:145–153` | `FileBind` 调用和定义均已注释。删除未注册的上传链、OSS 初始化、关联配置与过期文档 | `http/router/api.go` 仍在提供 `/upload` 静态读取，保留路由和已有文件 |
| `cmd/apimain.go:117–135`、`global/global.go`、`lib/cache/` | 只发现 `global.Redis`、`global.Cache` 的初始化，未见业务读取。先断开启动依赖，核实对外复用后再单独清理包、配置、测试及专属依赖 | OAuth 用 `service/oauth.go:65–122` 独立的并发状态表和逐项锁。限流、验证码、绑定锁与审计回执另有实现，均保留 |

**第二批候选。** `AddressBook.Detail`、`LoginLog.Detail`、`Rustdesk.CmdUpdate` 有控制器实现，当前管理路由未挂载。核对管理前端和对外 API 清单后再移除。`is_my` 在多个请求结构中声明，当前个人范围来自登录身份和路由。清理服务端冗余字段时仍要保留前端组件自身的 `is_my` 属性用途。

## 4. 首个业务改造，地址簿与共享

### 4.1 一个授权入口，保留不同操作

当前 `http/controller/api/ab.go:451–522` 解析和校验 GUID，`service/addressBook.go:174–227` 查询权限，`SharedProfiles` 又自行合并个人、群组规则。将 GUID 编解码留在 HTTP 层，将以下判断移到地址簿模块。共享目录批量加载规则，单条操作按集合加载，两者共用同一权限计算函数。

| 操作 | 所需权限 | 用例内必须验证 |
| --- | --- | --- |
| `Peers`、`PTags` | 读 | 组与所有者匹配，集合归该所有者，默认集合仅本人可用 |
| `PeerAdd`、`PeerUpdate`、`TagAdd`、`TagRename`、`TagUpdate` | 读写 | 取个人与所属组授权中较高的级别。所有者拥有完全控制权 |
| `PeerDel`、`TagDel` | 完全控制 | 校验与写入共用事务，写入条件带所有者和集合 |
| 后台管理、个人管理 | 对应路由授权和资源归属 | 管理员可指定目标用户，个人端绑定当前用户。管理员进入个人页仍按本人处理 |

建议把下面的私有方法作为写操作的共同入口。示例中的 `resolve` 负责核对用户、组、集合和权限，`change` 由模块内部提供。HTTP 调用方只能调用 `UpdatePeer` 等具名用例，不能自行传入较低的权限级别。

```go
type BookRef struct {
    GroupID, OwnerID, CollectionID uint
}

func (s *Service) changeBook(ctx context.Context, actor Actor, ref BookRef,
    need Permission, change func(*gorm.DB, BookRef) error) error {
    return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
        book, level, err := s.resolve(tx, actor, ref)
        if err != nil {
            return err
        }
        if level < need {
            return ErrNoAccess
        }
        return change(tx, book)
    })
}
```

- `ComposeGuid` 已生成三段。现有 `ParseGuid` 将两段及多于三段的输入解释为默认集合。新契约只接受三段无符号整数，组和用户必须非零，集合允许为零。当前客户端样本通过后再收紧，错误格式不得悄悄选中默认集合。
- 若同一集合、对象类型、目标 ID 存在多条规则，当前单项查询用 `First`，目录按最大值聚合。先查重并核实授权，不自动选更高权限。更新和撤销授权与受保护写入应使用一致的锁顺序或受限 SQL，单有事务仍需验证并发撤权。
- `PeerUpdate` 目前使用 `gin.H` 及 `fid.(string)`。改成显式输入类型，`id` 必须为非空字符串，允许更改的字段仍只有 `password/hash/tags/alias`。用可选字段区分缺省和清空，单独测试 `null`、空数组、空字符串。`forceAlwaysRelay` 在个人协议为字符串，在后台和快照中为布尔值，分别解码后统一为布尔值。

### 4.2 分开列表、完整快照和按 ID 批处理

| 语义 | 现状 | 目标 |
| --- | --- | --- |
| 列表 | 管理页有分页。个人设备与标签各取前 1,000 条，自有集合取前 100 个，Web 配置取默认集合前 100 条 | 先锁定各端现有响应形状和排序，再单独确定哪些调用可以翻页，哪些需要完整结果 |
| 完整快照 | `GET/POST /api/ab` 的 `data` 与 `tag_colors` 是嵌套 JSON 字符串，上传按完整集合替换 | 保留 `service/addressbook_sync.go` 的完整读取、地址与标签原子写入、默认集合隔离、零值和元数据补齐。编码细节只在快照适配器中出现 |
| 按 ID 批处理 | 两处 `BatchCreateFromPeers` 用 `List(1, len(ids), ...)`，个人端 `BatchUpdateTags` 固定取 999 条 | 单独实现按 ID 分批读写，不与 UI 页大小共用上限。查询和写入都带授权范围 |

**一处应该独立修复的问题。** `http/controller/admin/addressBook.go:320–362` 和 `my/addressBook.go:202–247` 用总数核对选中项，但遍历的是分页后的结果。按当前逻辑，若数据库接受 1,001 个参数且全部有效，`Total` 可以是 1,001，实际只遍历 1,000 条。循环中的 `Create` 错误也没有返回。该结论来自分支走读，尚未做运行复现。

建议新增 `ImportPeers(ctx, actor, target, peerRowIDs, tags)`，保留两个 HTTP 入口。

1. 校验空输入和重复 ID。个人端仅可导入本人设备，管理员能选择来源设备及目标用户。非默认集合需核对目标所有者。原管理端只检查集合存在，补充归属检查须单列为行为修正。
2. 在一个事务中分批读取所有请求的 `row_id`，按完整集合核对缺失项。预取目标用户、集合下已有的设备 ID，跳过已存在地址。保留 `BatchCreate` 的多用户规则，避免将两个批量操作误合并。
3. 可沿用 `addressbook_sync.go` 的 500 项查询批次和 25 行插入批次作为起点。每步返回错误，末批失败整体回滚。并发导入按目标串行，现存重复项先盘点，未经核实不加会拒绝现有数据的唯一约束。
4. `BatchUpdateTags` 分批按本人及所选行更新，保留当前仅处理可见匹配项的语义。新增测试覆盖 999、1,000、1,001 条，混合归属、数据库错误、末批失败和重复导入。不要改大全局页长来掩盖截断。

### 4.3 个人与管理端的复用尺度

| 成对控制器 | 可以共用 | 必须区分 |
| --- | --- | --- |
| `addressBook`、`tag` | 过滤、集合名称预加载、归属校验、字段映射 | 个人端固定本人，管理端可按用户过滤。集合筛选未传和显式传 0 含义不同 |
| `addressBookCollection`、`addressBookCollectionRule` | 目标存在性、禁止分享给自己、重复规则判定和删除事务 | 个人端编辑要校验原记录和目标集合两处归属。保留删除集合时规则、地址和标签一起回滚 |
| `peer` | 在线时间、设备字段筛选与分页 | 个人端限制本人，管理端的额外过滤保留。团队目录另按用户组可见性处理 |
| `loginLog` | 列表查询与排序 | 个人端隐藏已删记录、执行软删除，管理端保留全局查看与物理删除 |
| `shareRecord` | 列表、删除与按 ID 查找 | 个人端批量删除须全部属于本人，管理端按已有权限执行。匿名访客取分享单独核验有效期 |

建议以个人分享记录批量删除作为第一处可运行的改造。`http/controller/admin/my/shareRecord.go` 先分页计数再调用仅按 ID 删除的 `service/shareRecord.go`。改为直接在同一事务中限定归属，匹配数不足即回滚。例中 `userID` 只能来自认证主体，沿用原接口对重复 ID 报错的行为。

```go
func (s *ShareRecordService) DeleteMine(ctx context.Context, userID uint, ids []uint) error {
    if userID == 0 || len(ids) == 0 {
        return ErrInvalidInput
    }
    return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
        for start := 0; start < len(ids); start += 500 {
            batch := ids[start:min(start+500, len(ids))]
            result := tx.Where("user_id = ? AND id IN ?", userID, batch).
                Delete(&model.ShareRecord{})
            if result.Error != nil {
                return result.Error
            }
            if result.RowsAffected != int64(len(batch)) {
                return ErrItemNotFound
            }
        }
        return nil
    })
}
```

管理员入口使用单独的 `DeleteAsAdmin`，显式检查管理权限。不要用 `userID == 0` 表示全局范围。访客分享的 `ShareRecord` 目前只记录用户和设备 ID，不含集合 ID。保留同一设备存在于多集合时的现有查找方式，另测新建、到期和撤销，不在本次整理中重写旧分享链接。

## 5. 通用列表查询和错误处理

从 `service/shareRecord.go`、`loginLog.go` 和 `group.go` 迁移，随后覆盖 `addressBook.go`、`audit.go`、`oauth.go`、`peer.go`、`serverCmd.go`、`tag.go` 和 `user.go`。当前多处 `Count/Find` 未检查错误，控制器传入 `func(*gorm.DB)` 组装 SQL。改为具体查询对象，模块在内部生成范围与筛选，通用函数只处理分页。

```go
type Scope func(*gorm.DB) *gorm.DB

func FindPage[T any](base *gorm.DB, page, size uint, filter, view Scope,
    out *[]T) (model.Pagination, error) {
    page, size = NormalizePagination(page, size)
    meta := model.Pagination{Page: int64(page), PageSize: int64(size)}
    build := func() *gorm.DB {
        return filter(base.Session(&gorm.Session{}))
    }
    if err := build().Count(&meta.Total).Error; err != nil {
        return meta, err
    }
    err := view(build()).Scopes(Paginate(page, size)).Find(out).Error
    return meta, err
}
```

调用方传入已设置上下文和 `Model` 的 `base`，`filter` 必填，包含身份范围与查询条件。`view` 仅负责排序、选择列和预加载，没有附加操作时传恒等函数。保留原列表 JSON 字段、页码和页长上限、主键兜底排序、令牌列表脱敏。接口层区分“记录不存在”“空列表”和“数据库错误”。错误修正与纯移码分开验证，不将 SQL 错误文本直接传给前端。

保留明确的例外。审计需基于原始请求体判重，地址簿快照不能分页，设备列表与会话列表有各自的字段投影。对上述操作共用一个万能 CRUD 控制器会再次把业务差异变成条件分支。

## 6. 登录、会话和设备归属

### 6.1 同一用例，多种响应

`http/controller/admin/login.go` 和 `http/controller/api/login.go` 都在做凭据校验、限流、用户状态检查与会话签发。后台的 `OidcAuthQuery` 还直接调用了 `api.Oauth.OidcAuthQueryPre(c, true)`。后者管理授权码、写 HTTP 响应并返回用户，导致后台轮询受客户端控制器实现影响。

| 新用例 | 从哪里移入 | 留在 HTTP 边界的差别 |
| --- | --- | --- |
| `SignInPassword(ctx, attempt)` | 两个 Login、`service/user.go:51–95,140–186` | 后台验证码及 101/110 业务码，客户端设备字段、Web 标记和 `access_token` |
| `Authenticate(ctx, token)`、`RefreshIfDue(ctx, session)` | `middleware/admin.go`、`rustauth.go`、`UserService.InfoByAccessToken` | 后台读 `api-token`，客户端读 Bearer。保留后台缺凭据时 HTTP 200 加业务码 403、停用时 401 以及客户端 401。公开的 `config/admin` 可选认证且不续期 |
| `BeginLogin`、`PollLogin`、`CompleteCallback` | `admin/login.go:187–239`、`api/ouath.go`、`service/oauth.go` | 后台和客户端按各自协议序列化等待、失败和成功。回调继续支持页面、跳转和本地化消息 |
| `Issue`、`Revoke`、`ChangePassword` | `user.go`、`session_token.go`、`device_session.go` | 令牌仅签发时返回，列表只展示指纹，注销失败时后台保留本地登录态 |

先把 `PollLogin` 提取成返回 `(PollResult, error)` 的函数。结果分等待与已签发，错误区分过期、范围不匹配、账号不可用和持久化失败。保留授权码五分钟有效期、登录和绑定动作隔离、后台与客户端隔离、设备 ID/UUID 核对、锁内一次性消费、PKCE 和 nonce 检查。后台再也不需要实例化客户端控制器。将拼写错误的 `ouath.go` 改为 `oauth.go` 可独立提交。

以下规则单独写回归测试。

- 两端共享失败次数。参数解析失败也按原逻辑计数，每次失败只记一次。禁止密码登录、注册开关、自动跳转、验证码阈值和封禁阈值继续生效。LDAP 只有明确查无此人时才允许本地认证，连接、搜索、组或状态校验失败均拒绝。相同邮箱仍需显式绑定。
- 当前配置支持 JWT 和随机不透明令牌。两者都查会话摘要及账号状态，保留 JWT 到期上限、签名密钥绑定、独立撤销、剩余有效期小于配置时长三分之一时尝试续期。不能用只解析 JWT 的旧中间件替代。
- `service/user.go:140` 签发时锁定并重查用户，创建会话、记录登录和协调设备归属共用事务。改密、注销、删除设备、撤销令牌保留各自的事务和设备锁顺序。保持手动归属优先，当前所有者仍有有效会话时不抢占，否则按现有顺序选有效会话或解绑。

### 6.2 哪些双路径属于现有能力

| 看起来像兼容的逻辑 | 判断和处理 |
| --- | --- |
| 空 UUID 首次补齐 | `service/peer.go:46` 虽写着 legacy，`http/request/admin/peer.go` 和管理端创建流程仍允许空 UUID。保留首次绑定、已绑定后拒绝冲突、设备 ID 唯一、不同 ID 可共用 UUID，以及 30 秒心跳写入节流 |
| 两条 Web 配置接口 | `http/controller/api/webClient.go:25,102` 的普通版还返回默认地址簿设备，V2 只返回连接配置。内置 `resources/web/js/dist/index.js` 直接引用普通版和访客分享端点。只复用基础配置构造函数 |
| 两个 Web 路径 | `http/controller/admin/config.go:48` 按 `web2/index.html` 选择路径，前端补丁 `patches/rustdesk-api-web-theme.patch:5131` 的跳转参数不同。统一路径判断，保留两个挂载、配置脚本和分享 URL。覆盖关闭、只有内置版、安装第二版三种状态 |
| 默认快照与 Personal 接口 | `rustdesk.personal` 决定 `/api/ab/personal` 返回 GUID 还是 `null`。两套同步的写入语义不同，保留全量替换能力与逐项编辑能力，收敛到同一地址簿模块 |
| 审计空动作和可选 nonce | `service/audit.go:36–54` 空动作会更新已有连接信息。无 nonce 直接写入，有 nonce 时按设备和事件判重。只在全部当前上报方支持后才考虑必填 nonce。来源限制是独立配置，保留 256 KiB 审计上限、冲突 409、回执保留 24 小时和每小时清理 |
| IPv6/IPv4、SQLite/PostgreSQL、Windows/其他系统 | 属于传输、存储和平台能力。保留服务器命令双栈、数据库各自的锁及参数限制、不同平台的启动逻辑 |

## 7. 旧版本兼容的退出步骤

### 7.1 数据库只维护一个起点

`cmd/apimain.go:198–328` 已在版本足够时跳过迁移，收益主要是降低未来升级和测试成本。建议保留自动初始化及后续增量升级，取消旧版直接跨代升级。以 269 为最低可接入结构，用下一空闲版本执行必要的收尾迁移。

| 输入状态 | 新版处理 |
| --- | --- |
| 真正空库 | 持迁移锁，建当前全部表和索引，初始化默认组、共享组及管理员一次。必须包含 `Peer` 的 `uidx_peers_id`，现有主 `AutoMigrate` 列表把它交给了 `MigratePeerIdentity` |
| 已有 269 库 | 检查实际结构、令牌列、唯一索引和绑定字段，执行未应用的增量，禁止重跑初始化、回填邮箱或重置管理员 |
| 低于 269、已有业务表却无可靠版本、结构冲突 | 写入前报告并停止。确需带入的数据由冻结的旧版程序在备份副本上一次性升级到 269，验收后再接入。新版运行包不携带历代修补逻辑 |
| 高于程序支持的版本 | 拒绝写入并报告版本不匹配，避免当前 `previous.Version >= version` 直接放行未知结构 |

所有路径保留并发启动保护、获取锁后复查版本、失败不推进版本。新库首次建版本表也需串行化。SQLite 与 PostgreSQL 分别验证。不要在判断是否支持该库之前先执行全表 `AutoMigrate`。

### 7.2 有数据时不能直接删的字段和代码

| 退出项 | 必须满足的条件 | 达标后删除 |
| --- | --- | --- |
| 245/246 之前的 OAuth 修补 | 核对现存 `op`、`oauth_type`、提供方、用户和外部身份绑定，确认不再依赖 `third_type`，核对对外序列化 | `cmd/apimain.go:260–286` 旧 SQL、`model/userThird.go` 的 `ThirdType`。保留 `op` 与 `oauth_type` 两个不同概念 |
| 268 前明文会话、269 前设备结构 | 无明文令牌列，摘要和 JWT 证明可用，设备 ID 唯一索引存在。重复 ID 或所有权冲突停止处理，禁止自动合并 | 将 `MigrateSessionTokens` 的旧列回填、`MigratePeerIdentity` 的旧索引清理移出常规运行路径。保留新库建表、索引与当前签发逻辑 |
| 旧 32 字符令牌 | 只统计尚未到期的 `legacy_token` 记录。沿用不续期规则至自然过期，处理相关设备归属后再清理 | `model/userToken.go` 的 `LegacyToken`、签发时长度判定和续期例外。不能提前移除续期保护，否则旧会话可能被延长 |
| MD5 本地密码 | 分类统计 bcrypt、有效旧格式、无本地密码和未知格式。旧账号利用当前版本完成登录升级，未完成者走已有受控重置流程。不可从旧摘要直接推算原密码的 bcrypt 值 | `utils/password.go` 回退、`service/user.go:75–94` 条件升级、`utils/tools.go` 仅供旧密码使用的辅助函数。同步改 `admin/user.go:249` 和测试。保留并发改密校验及会话撤销 |

**发布和回退。** 预检只输出数量和结构状态，不输出身份详情、口令或令牌。先在隔离副本上演练，记录各表行数、绑定关系、有效会话、设备归属和集合可见性。切换时停旧写入，备份并验证可恢复，单实例执行升级，验收后再开放写入。先停止读写旧列，确认无依赖后另一个迁移再删列。出现差异立即中止。未变更结构可退程序，已做破坏性变更要恢复匹配的数据库和程序。开放写入后需先处理新增数据，不能直接覆盖。

## 8. 路由、协议与文档的整理顺序

按 `http/router/api.go` 和 `admin.go` 中启用的注册语句展开路由组，与 `docs/api/api_swagger.json`、`docs/admin/admin_swagger.json` 比对。统一 `:guid` 与 `{guid}`，方法和完整路径必须同时匹配。含 Web Client 的三个可选业务入口，排除 Swagger UI、静态挂载和根跳转。此处记录静态上限，未启动 Gin。核对时逐项检查了下表的 42 个单侧条目。

| 范围 | 注册 | 文档 | 一致 | 仅注册 | 仅文档 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 客户端及 Web 接口 | 40 | 34 | 30 | 10 | 4 |
| 管理后台及个人中心 | 113 | 101 | 93 | 20 | 8 |
| 合计 | 153 | 135 | 123 | 30 | 12 |

**鉴权顺序也要纳入基线。** `http/router/admin.go` 中的 `/api/admin/address_book/shareByWebClient`、`/api/admin/peer/simpleData` 和部分 OAuth 操作注册在 `AdminPrivilege` 之前，已登录普通用户也能使用。整理路由时用显式的公开、登录、管理员分组保留这些差异。`/api/shared-peer` 仍由分享令牌和有效期控制，不能统一套用登录中间件。

### 8.1 差异明细

以下按前缀合并列出。一个方法写错会同时出现在两列，差异数不能直接当作缺失功能数。

| 前缀及方法 | 仅在 Gin 注册 | 仅在已提交的 Swagger 中 |
| --- | --- | --- |
| `/api` GET | `/oauth/callback`、`/oauth/login`、`/oauth/msg`、`/oidc/login`、`/oidc/msg`、`/user/info` | `/currentUser`、`/server-config`、`/server-config-v2` |
| `/api` POST | `/currentUser`、`/server-config`、`/server-config-v2` | — |
| `/api` DELETE | `/ab/peer/{guid}` | `/ab/peer/add/{guid}` |
| `/api/admin` GET | `/captcha`、`/login-options`、`/oauth/info`、`/rustdesk/cmdList` | `/address_book/detail/{id}`、`/file/oss_token`、`/login_log/detail/{id}`、`/user/myOauth` |
| `/api/admin` POST | `/address_book/batchCreateFromPeers`、`/address_book/shareByWebClient`、`/my/address_book/batchCreateFromPeers`、`/my/address_book/batchUpdateTags`、`/oauth/bind`、`/oauth/bindConfirm`、`/oauth/confirm`、`/oauth/unbind`、`/peer/simpleData`、`/rustdesk/cmdCreate`、`/rustdesk/cmdDelete`、`/rustdesk/sendCmd`、`/user/changePwd`、`/user/groupUsers`、`/user/myOauth`、`/user/register` | `/address_book/share`、`/file/upload`、`/login-options`、`/user/updatePassword` |

### 8.2 下线候选与保留依据

1. **回调别名。** 四个 GET 入口共用 `OauthCallback`。当前 `service/oauth.go:214` 构造 `/api/oidc/callback`，两份回调页面引用 `/api/oidc/msg`。建议保留这两个标准入口。核实当前客户端、外部提供方回调登记和 Web SSO 跳转后，退役 `/api/oauth/{callback,login,msg}` 和 `/api/oidc/login`。不动 `/api/admin/oauth/*` 的确认、绑定、解绑和管理功能。
2. **用户信息。** `POST /api/currentUser` 和 `GET /api/user/info` 共享 `User.Info`。内置 `resources/web/main.dart.js` 引用前者，`http/http_test.go` 覆盖后者。先保留两个薄路由，当前调用方统一后才删多余入口。禁止照文档改成 `GET /api/currentUser`。
3. **格式兼容。** `api/login.go` 同时输出 `common-oidc/` 和 `oidc/` 选项，`api/ouath.go:95` 的等待响应有 Web Client 1.4.2 特例。当前端、桌面端和选配 Web 版样本证明只需一种格式后精简。证据不足时只在响应适配器保留差异。
4. **文档同步。** 先改控制器注解，再生成两套 Swagger。仅文档存在的旧地址不自动补路由。内部或条件入口可在测试白名单中注明原因。验收以未解释的差异为零为准。现有序列化差异如 `null`、空字符串、`{}`、`total: 0`、HTTP 状态和业务码必须分别比对。

## 9. 构建和前端维护

- `generate_api.go:5` 和 `generate_run.go:3` 都包含启动服务器的生成指令。将运行命令移出生成流程，保留独立的文档生成目标。现状下避免把全仓 `go generate` 用作纯文档校验。
- `.github/workflows/build.yml` 和 `build_test.yml` 已共用 `validate.yml`，仍重复前端准备、Swagger 生成和多平台编译。先提取共同脚本，保留各自的触发、发布权限、制品命名、镜像标签和平台矩阵。前端可按锁定输入构建一次供各平台复用，核对最终资源、版本标记和校验值。
- 管理后台来自 `rustdesk-api-web@3998c2a` 加 logout 和 theme 补丁。主题补丁有 7,979 行，包含导航、设备交互、授权与链接逻辑。按功能拆分可独立应用的补丁，构建和开发镜像共用同一清单。保留 `scripts/verify-admin-frontend.cjs` 对导航权限、双视图选中状态、设备动作和服务端注销顺序的检查。真实页面另验 `rustdesk://`、`rustdeskmcp://` 和两种 Web 跳转。

## 10. 推荐提交顺序及验收

各步单独审查，纯重构阶段要求与基线等价。行为修正、接口退役和数据迁移各自独立发布。

| 次序 | 工作项 | 必须通过的验证 |
| --- | --- | --- |
| 1 | 记录当前路由、请求与响应，修正文档 | 用 `newRouter().Routes()` 比对开关组合。Web 开启 153 条、关闭 150 条业务路由为静态预期。另验静态路径、模板、跳转、Swagger UI，以及匿名、本人、他人、管理员四种身份 |
| 2 | 局部删除、取消闲置初始化、显式构造第一个服务 | 路由无差异，两个不同配置及数据库的服务实例互不影响，服务端和重置密码命令均能初始化 |
| 3 | 分享记录与分页试点，再合并七组控制器共用部分 | `TestPaginationBoundsAndMetadata` 加数据库错误、排序、集合筛选、个人范围、软硬删除、跨用户批量回滚测试 |
| 4 | 地址簿授权与同步拆分，随后独立修复批量截断 | `TestDefaultAddressBook*`、`TestDeleteCollectionRollsBack`，增加九种操作、个人与组规则冲突、零值、超千条、跨集合、并发撤权及失败回滚 |
| 5 | 登录、OAuth、会话和设备归属 | `TestAuthenticationRoutes`、`TestDeviceSessionOwnership`、`TestLDAP*`、`TestPeer*`。同步覆盖令牌过期、撤销、并发改密、重复授权码、同邮箱绑定、首次上报冲突和审计重试 |
| 6 | 清除剩余全局依赖，整理构建 | 业务模块不再读 `service.AllService`，控制器不再拼 GORM 条件。验证管理端、Web 登录、设备连接、游客分享与到期、命令权限、国际化、请求限制和 `TestAuditReceipts` |
| 7 | 数据基线、旧格式及别名退出 | 将 `cmd/apimain_test.go`、`cmd/peer_migration_test.go` 的历史升级用例留给一次性升级验证。新版增加空库、269、缺版本、过新、重复启动、失败回滚测试。每个删除项均有数据或调用方证据 |

现有 CI 在 `.github/workflows/validate.yml` 运行 Go 竞态测试、部分 PostgreSQL 测试和管理前端验证。新增的分页、权限、批量和迁移用例应在 SQLite 与隔离的 PostgreSQL 测试库都执行，核对实际用例名能被 CI 的筛选表达式选中。对比改造前后同一批数据的结果集、数据库写入、SQL 次数与错误返回，未取得数据前不承诺提速比例。

**建议第一轮止于第 4 步。** 先交付可复核的接口清单、无效代码清理和地址簿改造。此时无需删除任何在用协议或生产字段，即可验证新的依赖组织、权限复用、批处理和测试方式是否值得推广。
