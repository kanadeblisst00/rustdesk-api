#!/usr/bin/env node
// Run against the fixed upstream checkout after applying patches/admin.series.
const fs = require('node:fs')
const path = require('node:path')
const assert = require('node:assert/strict')
const { createRequire } = require('node:module')
const root = path.resolve(process.argv[2] || '.')
const requireFrontend = createRequire(path.join(root, 'package.json'))
const { parse, compileScript, compileTemplate } = requireFrontend('@vue/compiler-sfc')
const walk = dir => fs.readdirSync(dir, { withFileTypes: true }).flatMap(entry => entry.isDirectory() ? walk(path.join(dir, entry.name)) : [path.join(dir, entry.name)])
// Exercise the actual URL builders without launching applications or connecting to a device.
function verifyConnectionLinks() {
  const vm = require('node:vm')
  const store = new Map()
  const app = { setting: { appConfig: {}, rustdeskConfig: {} } }
  const context = vm.createContext({
    URL,
    ref: requireFrontend('vue').ref,
    localStorage: { getItem: key => store.get(key), setItem: (key, value) => store.set(key, value) },
    useAppStore: () => app,
    window: { location: { origin: 'https://web.example' }, open: (...args) => { context.opened = args } }
  })
  for (const file of ['peer.js', 'webclient.js']) {
    const source = fs.readFileSync(path.join(root, 'src/utils', file), 'utf8')
    vm.runInContext(source.replace(/^import .*$/gm, '').replace(/^export /gm, ''), context, { filename: file })
  }
  const id = 'desk/1 ?#'
  context.id = id
  for (const scheme of ['rustdesk', 'rustdeskmcp']) {
    vm.runInContext(`selectDesktopClient('${scheme}'); connectByClient(id)`, context)
    assert.equal(store.get('rustdesk-desktop-client'), scheme)
    assert.equal(context.window.location.href, `${scheme}://connection/new/desk%2F1%20%3F%23`)
  }
  for (const [client, url] of [['/webclient/', '/webclient/#/?id='], ['/webclient2/', '/webclient2/#/']]) {
    app.setting.appConfig.web_client_path = client
    vm.runInContext('toWebClientLink({ id })', context)
    assert.deepEqual(context.opened, [url + 'desk%2F1%20%3F%23', '_blank', 'noopener'])
    for (const server of ['', 'https://api.example']) {
      app.setting.rustdeskConfig.api_server = server
      assert.equal(vm.runInContext('getWebClientShareUrl(id)', context),
        (server || 'https://web.example') + client + '#/?share_token=desk%2F1%20%3F%23')
    }
  }
}

async function main() {
  verifyConnectionLinks()
  const files = walk(path.join(root, 'src')).filter(file => file.endsWith('.vue'))
  for (const file of files) {
    const { descriptor, errors } = parse(fs.readFileSync(file, 'utf8'), { filename: file })
    assert.equal(errors.length, 0, `${file}: ${errors.join(', ')}`)
    const script = descriptor.script || descriptor.scriptSetup ? compileScript(descriptor, { id: file }) : null
    if (descriptor.template) {
      const result = compileTemplate({ source: descriptor.template.content, filename: file, id: file, compilerOptions: { bindingMetadata: script?.bindings } })
      assert.equal(result.errors.length, 0, `${file}: ${result.errors.join(', ')}`)
    }
  }
  const navigationSource = fs.readFileSync(path.join(root, 'src/layout/navigation.js'), 'utf8')
  const { workspaceSections, sectionFor, navigationTitle, sections } = await import('data:text/javascript;base64,' + Buffer.from(navigationSource).toString('base64'))
  const available = names => [{ children: names.map(name => ({ name, meta: { title: name } })) }]
  const member = workspaceSections(available(['MyInfo','MyPeer','MyAddressBookList','MyAddressBookCollection','MyTagList','MyLoginLog','MyShareRecordList']))
  assert.deepEqual(member.map(section => section.id), ['overview','devices','library','activity'])
  assert(!member.flatMap(section => section.routes).some(route => ['Peer','UserList','Oauth','ServerCmd'].includes(route.name)))
  const restricted = workspaceSections([{children:[{name:'UserAdd',meta:{hide:true}},{name:'Peer',meta:{title:'Peer'}}]}])
  assert.deepEqual(restricted.map(section => section.id), ['devices'])
  assert.deepEqual(workspaceSections([]), [])
  assert.equal(sectionFor('UserEdit').id, 'team')
  assert.notEqual(navigationTitle({name:'MyLoginLog',meta:{title:'LoginLog'}}), navigationTitle({name:'LoginLog',meta:{title:'LoginLog'}}))
  const names = sections.flatMap(section => section.names)
  assert.equal(new Set(names).size, names.length, 'Routes must not appear in multiple sections')
  const router = fs.readFileSync(path.join(root, 'src/router/index.js'), 'utf8').split('export const asyncRoutes = ')[1].split('export const lastRoutes')[0]
  const routeNames = [...router.replace(/\/\/[^\n]*/g,'').matchAll(/name:\s*'([^']+)'/g)].map(match => match[1]).filter(name => !['My','User'].includes(name))
  assert.deepEqual(routeNames.filter(name => !names.includes(name)), [], 'Every authenticated route must belong to a navigation section')
  for (const relative of ['views/peer/index.vue','views/my/peer/index.vue']) {
    const source = fs.readFileSync(path.join(root, 'src', relative),'utf8')
    assert(source.includes('toggleRowSelection(row,value)'), 'Cards must share the table selection model')
    for (const action of ['tag="a" :href="desktopClientHref(row.id)"','tag="a" :href="webClientHref(row)" target="_blank" rel="noopener"','toAddressBook(row)']) assert(source.includes(action), `Missing device action: ${action}`)
  }
  const auth = fs.readFileSync(path.join(root,'src/layout/components/setting/index.vue'),'utf8')
  assert(auth.includes("url: '/logout'"), 'Missing server logout')
  assert(auth.indexOf("url: '/logout'") < auth.indexOf('userStore.logout()'), 'Server revocation must precede local logout')
  assert(auth.includes('if (!revoked) return'), 'Failed logout must retain the session')
  console.log(JSON.stringify({status:'passed', vueComponents:files.length, authenticatedRoutes:routeNames.length, checks:['SFC script/template compilation','role-filtered navigation','hidden routes','route coverage','distinct personal/admin labels','device action and selection contracts','desktop and web connection URLs','server-side logout ordering']}, null, 2))
}
main().catch(error => { console.error(error); process.exitCode = 1 })
