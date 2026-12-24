# RustDesk API

[English Doc](README_EN.md)

本项目使用 Go 实现了 RustDesk 的 API，并包含了 Web Admin 和 Web 客户端。


<div align=center>
<img src="https://img.shields.io/badge/golang-1.22-blue"/>
<img src="https://img.shields.io/badge/gin-v1.9.0-lightBlue"/>
<img src="https://img.shields.io/badge/gorm-v1.25.7-green"/>
<img src="https://img.shields.io/badge/swag-v1.16.3-yellow"/>
<img src="https://goreportcard.com/badge/github.com/lejianwen/rustdesk-api/v2"/>
<img src="https://github.com/lejianwen/rustdesk-api/actions/workflows/build.yml/badge.svg"/>
</div>

## 搭配[lejianwen/rustdesk-server]使用更佳。
> [lejianwen/rustdesk-server]fork自RustDesk Server官方仓库
> 1. 解决了使用API链接超时问题
> 2. 可以强制登录后才能发起链接
> 3. 支持客户端websocket



# 特性

- PC端API
    - 个人版API
    - 登录
    - 地址簿
    - 群组
    - 授权登录
      - 支持`github`, `google` 和 `OIDC` 登录，
      - 支持`web后台`授权登录
      - 支持`LDAP`(AD和OpenLDAP已测试), 如果API Server配置了LDAP
    - i18n
- Web Admin
    - 用户管理
    - 设备管理
    - 地址簿管理
    - 标签管理
    - 群组管理
    - Oauth 管理
    - 配置LDAP, 配置文件或者环境变量
    - 登录日志
    - 链接日志
    - 文件传输日志
    - 快速使用web client
    - i18n
    - 通过 web client 分享给游客
    - server控制(一些官方的简单的指令 [WIKI](https://github.com/lejianwen/rustdesk-api/wiki/Rustdesk-Command))
- Web Client
    - 自动获取API server
    - 自动获取ID服务器和KEY
    - 自动获取地址簿
    - 游客通过临时分享链接直接远程到设备
- CLI
    - 重置管理员密码

## 功能


### API 服务 
基本实现了PC端基础的接口。支持Personal版本接口，可以通过配置文件`rustdesk.personal`或环境变量`RUSTDESK_API_RUSTDESK_PERSONAL`来控制是否启用

<table>
    <tr>
      <td width="50%" align="center" colspan="2"><b>登录</b></td>
    </tr>
    <tr>
        <td width="50%" align="center" colspan="2"><img src="docs/pc_login.png"></td>
    </tr>
     <tr>
      <td width="50%" align="center"><b>地址簿</b></td>
      <td width="50%" align="center"><b>群组</b></td>
    </tr>
    <tr>
        <td width="50%" align="center"><img src="docs/pc_ab.png"></td>
        <td width="50%" align="center"><img src="docs/pc_gr.png"></td>
    </tr>
</table>

### Web Admin:

* 使用前后端分离，提供用户友好的管理界面，主要用来管理和展示。前端代码在[rustdesk-api-web](https://github.com/lejianwen/rustdesk-api-web)

* 后台访问地址是`http://<your server>[:port]/_admin/`
* 初次安装管理员为用户名为`admin`，密码将在控制台打印，可以通过[命令行](#CLI)更改密码

  ![img.png](./docs/init_admin_pwd.png)

1. 管理员界面
   ![web_admin](docs/web_admin.png)
2. 普通用户界面
   ![web_user](docs/web_admin_user.png)

3. 每个用户可以多个地址簿，也可以将地址簿共享给其他用户
4. 分组可以自定义，方便管理，暂时支持两种类型: `共享组` 和 `普通组`
5. 可以直接打开webclient，方便使用；也可以分享给游客，游客可以直接通过webclient远程到设备
6. Oauth,支持了`Github`, `Google` 以及 `OIDC`, 需要创建一个`OAuth App`，然后配置到后台
    - 对于`Google` 和 `Github`, `Issuer` 和 `Scopes`不需要填写.
    - 对于`OIDC`, `Issuer`是必须的。`Scopes`是可选的，默认为 `openid,profile,email`. 确保可以获取 `sub`,`email` 和`preferred_username`
    - `github oauth app`在`Settings`->`Developer settings`->`OAuth Apps`->`New OAuth App`
      中创建,地址 [https://github.com/settings/developers](https://github.com/settings/developers)
    - `Authorization callback URL`填写`http://<your server[:port]>/api/oidc/callback`
      ，比如`http://127.0.0.1:21114/api/oidc/callback`
7. 登录日志
8. 链接日志
9. 文件传输日志
10. server控制

  - `简易模式`,已经界面化了一些简单的指令，可以直接在后台执行
    ![rustdesk_command_simple](./docs/rustdesk_command_simple.png)

  - `高级模式`,直接在后台执行指令
      * 可以官方指令
      * 可以添加自定义指令
      * 可以执行自定义指令

 
11. **LDAP 支持**。启用 LDAP 后，只有在用户搜索范围内确认没有对应用户名时，才会校验本地密码。目录连接或搜索失败时，密码登录会被拒绝。目录用户须通过 LDAP 密码、启用状态和分组检查，本地后台设置的停用状态也继续生效。
    - LDAP 连接须使用 TLS 1.2 或更高版本。`ldaps://` 直接启用 TLS，`ldap://` 会在发送凭据前执行 StartTLS。服务端证书必须匹配 URL 主机名或 IP。使用私有 CA 时，将 PEM CA 文件路径填入 `ldap.tls-ca-file`。旧的 `ldap.tls-verify` 设置已停用。升级前，原先使用明文 LDAP 或跳过证书验证的部署需要启用 TLS 并配置信任。

### Web Client:

1. 如果已经登录了后台，web client将自动直接登录
2. 如果没登录后台，点击右上角登录即可，api server已经自动配置好了
3. 登录后，会自动同步ID服务器和KEY
4. 登录后，会将地址簿自动保存到web client中，方便使用


### 自动化文档: 使用 Swag 生成 API 文档，方便开发者理解和使用 API。

1. 后台文档 `<youer server[:port]>/admin/swagger/index.html`
2. PC端文档 `<youer server[:port]>/swagger/index.html`
   ![api_swag](docs/api_swag.png)

### CLI

```bash
# 查看帮助
./apimain -h
```

#### 重置管理员密码
```bash
./apimain reset-admin-pwd <pwd>
```

## 安装与运行

### 相关配置

* [配置文件](./conf/config.yaml)
* 参考`conf/config.yaml`配置文件，修改相关配置。
* SQLite 是默认数据库。使用 PostgreSQL 时，将 `gorm.type` 设为 `postgresql`，并填写 `postgresql` 配置。
* 先在 PostgreSQL 中创建应用数据库，并为应用账号授予在目标 schema 中创建、修改和读写表的权限。服务启动时会初始化或升级表结构。切换数据库引擎前，需另行备份和迁移已有业务数据。
* 语言如果不设置默认为`zh-CN`

### 升级到数据库版本 271

SQLite 和 PostgreSQL 的空库会直接初始化到 271。已有库仅接受 269、270 或 271。非空库缺少版本记录、版本超出范围、缺列或设备 ID 唯一索引不正确时，服务会停止启动。不要手动改版本号。

1. 先在备份副本上演练。低于 269 的库须先用冻结版本 `23a3e78` 升至 269。该版本保留了 `TestDatabaseMigrationAuditReceipts` 和 `TestDatabasePeerIdentityMigration`。用 `SELECT id, COUNT(*) FROM peers GROUP BY id HAVING COUNT(*) > 1` 排查重复设备 ID，逐项核对 UUID、归属和会话。不同 ID 可以共用 UUID。
2. 在原版本处理预检报告的问题。旧 MD5 账号可通过原版本登录升级到 bcrypt，或使用原版本的 `reset-pwd`、`reset-admin-pwd` 重置。LDAP 和第三方账号可不设本地密码。核对 OAuth 绑定的用户、提供方、`op`、`oauth_type` 和 `open_id`。旧 32 字符会话须等到过期或在原版本撤销。
3. 切换前停止旧实例写入，备份并验证能恢复。保留 JWT 签名密钥，启动一个新版实例。服务在同一事务中移除不再需要的 `user_thirds.third_type` 和 `user_tokens.legacy_token`，核对受旧会话影响的设备归属，最后写入 271。失败时整个事务回滚。
4. 开放写入前，核对账号、组、绑定、有效会话、设备归属和地址簿可见范围。升级后如需回退，恢复配套的旧程序与升级前备份。若已产生新写入，先保全并核对新增数据。

#### 客户端接口切换

| 已移除 | 当前接口 |
| --- | --- |
| `GET /api/oauth/callback`、`GET /api/oauth/login`、`GET /api/oidc/login` | `GET /api/oidc/callback`。上线前核对身份提供方登记的完整回调地址 |
| `GET /api/oauth/msg` | `GET /api/oidc/msg` |
| `GET /api/user/info` | `POST /api/currentUser` |

`GET /api/login-options` 只返回一个 `common-oidc/` 条目。没有可用提供方时返回 `["common-oidc/[]"]`。管理后台的登录选项和绑定接口保持不变。

### 环境变量
环境变量和配置文件`conf/config.yaml`中的配置一一对应，变量名前缀是`RUSTDESK_API`
下面表格并未全部列出，可以参考`conf/config.yaml`中的配置。

| 变量名                                                    | 说明                                                                             | 示例                           |
|--------------------------------------------------------|--------------------------------------------------------------------------------|------------------------------|
| TZ                                                     | 时区                                                                             | Asia/Shanghai                |
| RUSTDESK_API_LANG                                      | 语言                                                                             | `en`,`zh-CN`                 |
| RUSTDESK_API_APP_WEB_CLIENT                            | 是否启用web-client; 1:启用,0:不启用; 默认启用                                               | 1                            |
| RUSTDESK_API_APP_REGISTER                              | 是否开启注册; `true`, `false`  默认`false`                                             | `false`                      |
| RUSTDESK_API_APP_SHOW_SWAGGER                          | 是否可见swagger文档;`1`显示，`0`不显示，默认`0`不显示                                            | `1`                          |
| RUSTDESK_API_APP_TOKEN_EXPIRE                          | token有效时长                                                                      | `168h`                       |
| RUSTDESK_API_APP_DISABLE_PWD_LOGIN                     | 是否禁用密码登录;  `true`, `false`  默认`false`                                          | `false`                      |
| RUSTDESK_API_APP_REGISTER_STATUS                       | 注册用户默认状态; 1 启用，2 禁用, 默认 1                                                      | `1`                          |
| RUSTDESK_API_APP_CAPTCHA_THRESHOLD                     | 验证码触发次数; -1 不启用， 0 一直启用， >0 登录错误次数后启用 ;默认 `3`                                  | `3`                          |
| RUSTDESK_API_APP_BAN_THRESHOLD                         | 同一 IP 在 10 分钟内的密码登录失败次数上限，达到后暂停登录 30 分钟。默认 `10`，`0` 为禁用。            | `10`                         |
| RUSTDESK_API_APP_AUDIT_ALLOWED_SOURCES | 允许上报连接和文件审计的 IP 或 CIDR，以逗号分隔。留空允许旧客户端直接上报。经反代时应设置可信代理。 | `10.0.0.0/24,192.0.2.10` |
| -----ADMIN配置-----                                      | ----------                                                                     | ----------                   |
| RUSTDESK_API_ADMIN_TITLE                               | 后台标题                                                                           | `RustDesk Api Admin`         |
| RUSTDESK_API_ADMIN_HELLO                               | 后台欢迎语，可以使用`html`                                                               |                              |
| RUSTDESK_API_ADMIN_HELLO_FILE                          | 后台欢迎语文件，如果内容多，使用文件更方便。<br>会覆盖`RUSTDESK_API_ADMIN_HELLO`                        | `./conf/admin/hello.html`    |
| -----GIN配置-----                                        | ----------                                                                     | ----------                   |
| RUSTDESK_API_GIN_TRUST_PROXY                           | 信任的代理 IP 或 CIDR 列表，以 `,` 分隔。默认使用直接连接的 IP。                                  | 192.168.1.2,192.168.1.3      |
| -----GORM配置-----                                       | ----------                                                                     | ---------------------------  |
| RUSTDESK_API_GORM_TYPE                                 | 数据库类型为 `sqlite` 或 `postgresql`，默认 `sqlite`                                                    | sqlite                       |
| RUSTDESK_API_GORM_MAX_IDLE_CONNS                       | 数据库最大空闲连接数                                                                     | 10                           |
| RUSTDESK_API_GORM_MAX_OPEN_CONNS                       | 数据库最大打开连接数                                                                     | 100                          |
| RUSTDESK_API_RUSTDESK_PERSONAL                         | 是否启用个人版API， 1:启用,0:不启用； 默认启用                                                   | 1                            |
| -----PostgreSQL 配置----- | ---------- | ---------- |
| RUSTDESK_API_POSTGRESQL_HOST | 数据库主机名或地址 | `127.0.0.1` |
| RUSTDESK_API_POSTGRESQL_PORT | 数据库端口 | `5432` |
| RUSTDESK_API_POSTGRESQL_USER | 数据库用户名 | `rustdesk` |
| RUSTDESK_API_POSTGRESQL_PASSWORD | 数据库密码 | |
| RUSTDESK_API_POSTGRESQL_DBNAME | 已创建的数据库名 | `rustdesk` |
| RUSTDESK_API_POSTGRESQL_SSLMODE | TLS 模式，跨主机部署可用 `verify-full` 校验证书和主机名 | `verify-full` |
| RUSTDESK_API_POSTGRESQL_TIME_ZONE | 数据库连接时区 | `Asia/Shanghai` |
| -----RUSTDESK配置-----                                   | ----------                                                                     | ----------                   |
| RUSTDESK_API_RUSTDESK_ID_SERVER                        | Rustdesk的id服务器地址                                                               | 192.168.1.66:21116           |
| RUSTDESK_API_RUSTDESK_RELAY_SERVER                     | Rustdesk的relay服务器地址                                                            | 192.168.1.66:21117           |
| RUSTDESK_API_RUSTDESK_API_SERVER                       | Rustdesk的api服务器地址                                                              | http://192.168.1.66:21114    |
| RUSTDESK_API_RUSTDESK_KEY                              | Rustdesk的key                                                                   | 123456789                    |
| RUSTDESK_API_RUSTDESK_KEY_FILE                         | Rustdesk存放key的文件                                                               | `./conf/data/id_ed25519.pub` |
| RUSTDESK_API_RUSTDESK_WEBCLIENT<br/>_MAGIC_QUERYONLINE | Web client v2 中是否启用新的在线状态查询方法; `1`:启用,`0`:不启用,默认不启用                            | `0`                          |
| RUSTDESK_API_RUSTDESK_WS_HOST                          | 自定义Websocket Host                                                              | `wss://192.168.1.123:1234`   |
| ----PROXY配置-----                                       | ----------                                                                     | ----------                   |
| RUSTDESK_API_PROXY_ENABLE                              | 是否启用代理:`false`, `true`                                                         | `false`                      |
| RUSTDESK_API_PROXY_HOST                                | 代理地址                                                                           | `http://127.0.0.1:1080`      |
| ----JWT配置----                                          | --------                                                                       | --------                     |
| RUSTDESK_API_JWT_KEY                                   | 自定义JWT KEY,为空则不启用JWT<br/>如果没使用`lejianwen/rustdesk-server`中的`MUST_LOGIN`，建议设置为空 |                              |
| RUSTDESK_API_JWT_EXPIRE_DURATION                       | JWT有效时间                                                                        | `168h`                       |


审计请求可以提供每条事件唯一的 `nonce`。在凭据清理前，同一设备在同一审计接口重发相同请求只会写入一次。去重凭据保留 24 小时，每小时清理过期记录。旧客户端可以省略 `nonce`。

### 运行

#### docker运行

1. 直接docker运行,配置可以通过挂载配置文件`/app/conf/config.yaml`来修改,或者通过环境变量覆盖配置文件中的配置

    ```bash
    docker run -d --name rustdesk-api -p 21114:21114 \
    -v /data/rustdesk/api:/app/data \
    -e TZ=Asia/Shanghai \
    -e RUSTDESK_API_LANG=zh-CN \
    -e RUSTDESK_API_RUSTDESK_ID_SERVER=192.168.1.66:21116 \
    -e RUSTDESK_API_RUSTDESK_RELAY_SERVER=192.168.1.66:21117 \
    -e RUSTDESK_API_RUSTDESK_API_SERVER=http://192.168.1.66:21114 \
    -e RUSTDESK_API_RUSTDESK_KEY=<key> \
    lejianwen/rustdesk-api
    ```

2. 使用`docker compose`，参考[WIKI](https://github.com/lejianwen/rustdesk-api/wiki)

#### 下载release直接运行

[下载地址](https://github.com/lejianwen/rustdesk-api/releases)

#### 源码安装

1. 克隆仓库
   ```bash
   git clone https://github.com/lejianwen/rustdesk-api.git
   cd rustdesk-api
   ```

2. 安装依赖

    ```bash
    go mod tidy
    #安装swag，如果不需要生成文档，可以不安装
    go install github.com/swaggo/swag/cmd/swag@v1.16.3
    ```

3. 编译后台前端，前端代码在[rustdesk-api-web](https://github.com/lejianwen/rustdesk-api-web)中
   ```bash
   cd resources
   mkdir -p admin
   git clone https://github.com/lejianwen/rustdesk-api-web
   cd rustdesk-api-web
   git checkout --detach 3998c2a9213fcd047252776d0f0db33e6717026c
   sh ../../scripts/build-admin.sh .
   cp -ar dist/* ../admin/
   cd ../..
   ```
4. 运行
    ```bash
    # 启用 Swagger 时，在项目根目录重新生成两套文档
    go generate generate_api.go
    # 启动服务
    go run ./cmd
    ```
   > 注意：使用 `go run` 或编译后的二进制时，当前目录下必须存在 `conf` 和 `resources`
   > 目录。如果在其他目录运行，可通过 `-c` 和环境变量
   > `RUSTDESK_API_GIN_RESOURCES_PATH` 指定绝对路径，例如：
   > ```bash
   > RUSTDESK_API_GIN_RESOURCES_PATH=/opt/rustdesk-api/resources ./apimain -c /opt/rustdesk-api/conf/config.yaml
   > ```
5. 编译，如果想自己编译,先cd到项目根目录，然后windows下直接运行`build.bat`,linux下运行`build.sh`,编译后会在`release`
   目录下生成对应的可执行文件。直接运行编译后的可执行文件即可。

6. 打开浏览器访问`http://<your server[:port]>/_admin/`，默认用户名密码为`admin`，请及时更改密码。


#### 使用`lejianwen/server-s6`镜像运行

- 已解决链接超时问题
- 可以强制登录后才能发起链接
- github https://github.com/lejianwen/rustdesk-server

```yaml
 networks:
   rustdesk-net:
     external: false
 services:
   rustdesk:
     ports:
       - 21114:21114
       - 21115:21115
       - 21116:21116
       - 21116:21116/udp
       - 21117:21117
       - 21118:21118
       - 21119:21119
     image: lejianwen/rustdesk-server-s6:latest
     environment:
       - RELAY=<relay_server[:port]>
       - ENCRYPTED_ONLY=1
       - MUST_LOGIN=N
       - TZ=Asia/Shanghai
       - RUSTDESK_API_RUSTDESK_ID_SERVER=<id_server[:21116]>
       - RUSTDESK_API_RUSTDESK_RELAY_SERVER=<relay_server[:21117]>
       - RUSTDESK_API_RUSTDESK_API_SERVER=http://<api_server[:21114]>
       - RUSTDESK_API_KEY_FILE=/data/id_ed25519.pub
       - RUSTDESK_API_JWT_KEY=xxxxxx # jwt key
     volumes:
       - /data/rustdesk/server:/data
       - /data/rustdesk/api:/app/data #将数据库挂载
     networks:
       - rustdesk-net
     restart: unless-stopped
       
```


## 其他

- [WIKI](https://github.com/lejianwen/rustdesk-api/wiki)
- [链接超时问题](https://github.com/lejianwen/rustdesk-api/issues/92)
- [修改客户端ID](https://github.com/abdullah-erturk/RustDesk-ID-Changer)
- [webclient来源](https://hub.docker.com/r/keyurbhole/flutter_web_desk)


## 鸣谢

感谢所有做过贡献的人!

<a href="https://github.com/lejianwen/rustdesk-api/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=lejianwen/rustdesk-api" />
</a>

## 感谢你的支持！如果这个项目对你有帮助，请点个⭐️鼓励一下，谢谢！

[lejianwen/rustdesk-server]: https://github.com/lejianwen/rustdesk-server

### 回归验证与本机构建

- `go test -mod=readonly -race -count=1 ./...` 和 `go vet -mod=readonly ./...` 可运行无外部服务的回归检查；`go.sum` 随源码提交，发布不再执行 `go mod tidy`。
- Redis 集成用例默认跳过。仅在隔离测试实例上设置 `RUSTDESK_TEST_REDIS_ADDR`（可选 `RUSTDESK_TEST_REDIS_PASSWORD`）后运行；测试使用独立键并在结束后删除。
- 设备唯一约束、并发上报和迁移回归默认使用临时 SQLite 数据库。设置 `RUSTDESK_TEST_POSTGRES_DSN` 后，可用 `go test -race -count=1 -timeout=240s -run '^(TestPeer|TestDatabasePeer)' ./service ./cmd` 验证 PostgreSQL。连接账号需有创建 schema 的权限；每个用例使用独立 schema 并在结束后删除，仅连接隔离测试数据库。
- `sh build.sh /绝对路径/新的产物目录` 使用已有本机 Go/CGO 工具链，不修改用户级 Go 配置、不覆盖已有目录。不传路径时使用 `CODEX_BUILD_ROOT`，未设置时使用 `$HOME/codex-builds` 下的独立任务目录。本地脚本只构建本机平台；多平台发布沿用 CI。
- Swagger 文档更新是独立步骤，使用项目锁定的 `swag v1.16.3`；构建脚本使用仓库内已有文档。
- HTTP 默认读头 10 秒、读请求 30 秒、写响应 60 秒、空闲 120 秒；请求体上限 8 MiB。可通过 `gin.read-header-timeout`、`read-timeout`、`write-timeout`、`idle-timeout`、`max-body-bytes` 及对应 `RUSTDESK_API_GIN_*` 环境变量配置正值；审计接口继续保留更严格的 256 KiB 上限。大型地址簿可按实际规模调高请求体上限。
- 通用分页默认每页 10 条，最大 1000 条，最大页码 1000000，响应返回实际生效值。旧地址簿全量同步读取不使用分页，只更新当前用户默认集合，并原子更新地址和标签。
