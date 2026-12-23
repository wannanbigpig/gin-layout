import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import assert from 'node:assert/strict'
import test from 'node:test'
import { assertCatalog, generateDocumentation } from './generate-api-documentation.mjs'

const catalog = [{ method: 'GET', path: '/example/:id', title: '示例', auth: '公开', parameters: [], responseExample: { code: 0 } }]
const openapi = 'openapi: "3.0.0"\ninfo:\n  version: "0.10.0"\npaths:\n  "/example/{id}":\n    get:\n      summary: "示例"\n      x-security-policy: "public"\n'
test('release documentation captures business fields, errors and upgrade guide for its backend version', (t) => {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), 'backend-api-docs-'))
    t.after(() => fs.rmSync(root, { recursive: true, force: true }))
    const write = (name, value) => { const file = path.join(root, name); fs.mkdirSync(path.dirname(file), { recursive: true }); fs.writeFileSync(file, value) }
    write('internal/global/common.go', 'var Version = "0.10.0"')
    write('docs/openapi.yaml', openapi)
    write('docs/release.json', '{"compatibleFrontend":{"min":"0.10.0","maxExclusive":"0.11.0"},"upgradeGuide":"docs/upgrades/0.10.0.md"}')
    write('docs/error_codes.json', '{"groups":[]}')
    write('docs/upgrades/0.10.0.md', '# Upgrade guide')
    const source = { apiCatalog: catalog, apiGroups: ['全部', '示例'], authDescription: { 公开: '无需凭证' } }
    const result = generateDocumentation(root, source)
    assert.equal(result.backendVersion, '0.10.0')
    assert.deepEqual(result.apiCatalog, catalog)
    assert.equal(result.upgradeGuide, '# Upgrade guide')
    assert.equal(result.openapi, openapi)
    write('internal/global/common.go', 'var Version = "0.11.0"')
    assert.throws(() => generateDocumentation(root, source), /版本/)
})
test('a release cannot retain an old catalog after routes or security change', () => {
    assert.doesNotThrow(() => assertCatalog(openapi, catalog))
    for (const change of [{ method: 'POST' }, { path: '/old' }, { title: '旧标题' }, { auth: '接口权限' }]) {
        assert.throws(() => assertCatalog(openapi, [{ ...catalog[0], ...change }]), /不一致/)
    }
    assert.throws(() => assertCatalog(openapi, [...catalog, ...catalog]), /数量/)
})
test('placeholder documentation cannot appear as completed release documentation', () => {
    for (const change of [{ source: 'fallback' }, { parameters: null }, { responseExample: null }]) {
        assert.throws(() => assertCatalog(openapi, [{ ...catalog[0], ...change }]), /尚未完善/)
    }
})

test('current upgrade verification checks the final migration cursor', () => {
    const root = new URL('../', import.meta.url)
    const { upgradeGuide } = JSON.parse(fs.readFileSync(new URL('docs/release.json', root), 'utf8'))
    const guide = fs.readFileSync(new URL(upgradeGuide, root), 'utf8')
    const latest = fs.readdirSync(new URL('data/migrations/', root)).filter((file) => file.endsWith('.up.sql')).sort().at(-1).split('_')[0]
    const check = guide.split('\n').find((line) => line.includes('command migrate version') && line.includes('dirty=false'))
    assert.equal(check?.match(/\d{14}/)?.[0], latest)
})

test('menu and department lists return arrays while menu detail exposes editable translations', async () => {
    const { apiCatalog } = await import('../docs/api/catalog.mjs')
    const get = (path) => apiCatalog.find((endpoint) => endpoint.path === '/admin/v1/' + path)
    for (const path of ['menu/list', 'department/list']) {
        const { parameters, responseExample: { data } } = get(path)
        assert.ok(Array.isArray(data.result), path)
        assert.equal('total' in data, false)
        assert.equal(parameters.some(({ name }) => name === 'page' || name === 'per_page'), false)
    }
    const menu = get('menu/list').responseExample.data.result[0]
    const detail = get('menu/detail').responseExample.data
    assert.equal('title_i18n' in menu, false)
    assert.equal('title' in detail, false)
    assert.equal(detail.title_i18n['zh-CN'], menu.title)
    assert.ok(detail.title_i18n['en-US'])
    assert.ok(Array.isArray(get('role/list').responseExample.data.data))
})

test('task and export examples use the numeric lifecycle contract', async () => {
    const { apiCatalog } = await import('../docs/api/catalog.mjs')
    const get = (path) => apiCatalog.find((endpoint) => endpoint.path === path)
    for (const path of ['/admin/v1/task/run/list', '/admin/v1/system/export/list']) {
        const endpoint = get(path)
        const filter = endpoint.parameters.find((item) => item.name === 'status')
        assert.equal(filter.type, 'integer')
        assert.match(filter.description, /6=等待重试/)
        assert.equal(endpoint.responseExample.data.data[0].status, 3)
    }
    const sendCode = get('/admin/v1/admin-user/profile-security/send-code')
    assert.equal(sendCode.requestBody.purpose, 1)
    assert.equal(get('/admin/v1/task/run/retry').responseExample.data.retry_from_run, 42)
    assert.equal(get('/admin/v1/log/request/self-detail').responseExample.data.change_summary.items[0].change_type, 2)
    const submit = get('/admin/v1/system/file/export').responseExample.data
    assert.equal(submit.status, 1)
    assert.equal(typeof submit.public_id, 'string')
    assert.equal(get('/admin/v1/system/dict/options').responseExample.data.result[0].value, 1)
})

test('registered async definitions restrict manual triggering without accepting the read-only flag', async () => {
    const { apiCatalog } = await import('../docs/api/catalog.mjs')
    const task = (name) => apiCatalog.find((endpoint) => endpoint.path === '/admin/v1/task/' + name)
    const [definition] = task('list').responseExample.data.data
    const config = task('operation-config')
    assert.equal(definition.business_submit_only, true)
    assert.equal(config.requestBody.task_code, definition.code)
    assert.equal(config.requestBody.allow_manual, 0)
    assert.equal('business_submit_only' in config.requestBody, false)
    assert.equal(config.responseExample.data.business_submit_only, true)
})

test('task examples distinguish execution, queue delivery and cancellation result notification', async () => {
    const { apiCatalog } = await import('../docs/api/catalog.mjs')
    const run = (name) => apiCatalog.find((endpoint) => endpoint.path === '/admin/v1/task/run/' + name)
    const detail = run('detail').responseExample.data
    const row = run('list').responseExample.data.data[0]
    for (const item of [row, detail]) {
        assert.equal(item.status, 3)
        assert.equal(item.can_cancel, false)
        assert.ok(item.cancel_block_reason)
        assert.equal(item.dispatch_status, 'sent')
        assert.equal(item.cancel_sync_status, 'pending')
        assert.ok(item.cancel_requested_at < item.finished_at)
    }
    assert.equal(run('cancel').responseExample.data.status, 9)
    assert.equal(run('events').responseExample.data.result.at(-1).event_type, detail.status)
    const personal = apiCatalog.find((endpoint) => endpoint.path === '/admin/v1/system/export/list').responseExample.data.data[0]
    for (const key of ['can_cancel', 'cancel_block_reason', 'dispatch_status', 'cancel_sync_status']) {
        assert.equal(key in personal, false)
    }
})

test('manual triggers, export delivery and task trends reflect the task center contract', async () => {
    const { apiCatalog } = await import('../docs/api/catalog.mjs')
    const endpoint = (name) => apiCatalog.find((item) => item.path === '/admin/v1/' + name)
    const taskID = endpoint('task/trigger').parameters.find((item) => item.name === 'task_id')
    assert.match(taskID.description, /Cron.*再次执行/)
    for (const name of ['list', 'detail']) {
        assert.match(endpoint('system/export/' + name).description, /dispatch_status=failed.*投递未确认/)
    }

    const stats = endpoint('task/run/stats')
    const trend = endpoint('task/run/stats/trend')
    assert.deepEqual(trend.parameters, stats.parameters)
    const summary = stats.responseExample.data
    assert.equal(summary.detail_time_basis, 2)
    assert.match(stats.description, /time_basis=detail_time_basis/)
    const points = trend.responseExample.data.result
    assert.ok(points.length > 0)
    const source = fs.readFileSync(new URL('../internal/resources/task_center.go', import.meta.url), 'utf8')
    const resource = source.match(/type TaskRunTrendPointResources struct \{([^}]+)\}/)[1]
    const fields = [...resource.matchAll(/json:"(\w+)"/g)].map(([, name]) => name).sort()
    for (const point of points) {
        assert.deepEqual(Object.keys(point).sort(), fields)
        assert.equal(point.window_size, 2)
        assert.ok(point.window_start >= summary.detail_start_time && point.window_start <= summary.detail_end_time)
    }
    for (const field of fields.filter((name) => name.endsWith('_count') || name === 'duration_total_ms')) {
        assert.equal(points.reduce((sum, item) => sum + item[field], 0), summary[field])
    }
})

test('dashboard examples keep daily totals, distributions and personal activity separate', async () => {
    const { apiCatalog } = await import('../docs/api/catalog.mjs')
    const data = (name) => apiCatalog.find((item) => item.path === '/admin/v1/dashboard/' + name).responseExample.data
    const stats = data('statistics')
    assert.equal(stats.trend.days.length, stats.window_days)
    assert.equal(stats.errors.total, stats.summary.total_errors)
    assert.ok(stats.errors.status_codes.length && stats.errors.biz_status_codes.length)
    assert.equal(stats.response_time.buckets.reduce((sum, bucket) => sum + bucket.count, 0), stats.summary.total_requests)
    assert.equal(stats.response_time.buckets.at(-1).lower_ms, 3000)
    assert.equal(stats.storage.total_size_bytes, stats.summary.storage_total_size_bytes)
    assert.equal(data('overview').trend.requests.at(-1), stats.trend.days.at(-1).request_count)
    assert.equal(typeof data('monitor').host.cpu.usage_percent, 'number')
    assert.equal(typeof data('monitor').runtime.goroutines, 'number')
    assert.equal(typeof data('monitor').app.online_sessions, 'number')
    assert.ok(data('personal').user_login.last_login)
    assert.ok(Array.isArray(data('personal').activities))
    assert.equal(typeof data('personal').summary.today_operations, 'number')
})
