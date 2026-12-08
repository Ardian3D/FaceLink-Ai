// Runs only from the isolated Go test harness. No external traffic or credentials.
import { chromium, expect } from '@playwright/test'
import { createServer } from 'vite'
import { request } from 'node:https'

const { LIVE_TEST_API: api, LIVE_TEST_CERT: cert, LIVE_TEST_KEY: key, LIVE_TEST_PIN: pin, LIVE_TEST_EMAIL: email, LIVE_TEST_ADMIN: admin, LIVE_TEST_PORT: port } = process.env
if (!api || new URL(api).hostname !== '127.0.0.1' || !cert || !key || !pin) throw new Error('Run via the isolated Go test harness')
process.env.VITE_LIVE_TELEMETRY_ENABLED = 'true'
process.env.VITE_API_BASE_URL = api
const frontend = await createServer({
  server: { host:'127.0.0.1', port:Number(port), strictPort:true, https:{cert,key} },
})
let browser
try {
  await frontend.listen()
  browser = await chromium.launch({ channel:process.env.FACELINK_BROWSER_CHANNEL || 'chrome',
    args:[`--ignore-certificate-errors-spki-list=${pin}`] })
  const page = await browser.newPage()
  await page.goto(`https://127.0.0.1:${port}`)
  await expect(page.getByTestId('event-detected')).toBeVisible()
  await page.getByRole('button',{name:'Live',exact:true}).click()
  await expect(page.locator('.event-row')).toHaveCount(0)
  await expect(page.locator('.banner')).toContainText('Operator access required')
  await page.locator('.banner').getByRole('button',{name:'Sign in'}).click()
  await page.getByLabel('Admin email').fill(email)
  await page.getByRole('button',{name:'Send code'}).click()
  await expect(page.getByLabel('Email code')).toBeVisible()
  // The code comes only from the fake sender in the Go test server.
  // Navigate a second page to the fixture-only HTTPS resource to avoid testing
  // an artificial CORS policy on the product router.
  const inbox = await browser.newPage()
  let code = ''
  await expect.poll(async () => {
    const reply = await inbox.goto(api+'/fixture/code')
    code = reply?.ok() ? (await inbox.locator('body').innerText()).trim() : ''
    return Boolean(code)
  }).toBe(true)
  await inbox.close()
  await page.getByLabel('Email code').fill(code)
  await page.getByRole('button',{name:'Verify and sign in'}).click()
  await expect(page.locator('.connection')).toHaveText('Connected')
  // Use the real existing admin route. The event is produced after the real SQLite write.
  const status = await new Promise((resolve,reject) => {
    const data = JSON.stringify({code:'LIVE101',title:'Isolated browser class'})
    const req = request(api+'/api/v1/classes',{ca:cert,method:'POST',
      headers:{Authorization:'Bearer '+admin,'Content-Type':'application/json','Content-Length':Buffer.byteLength(data)},
    },res=>{res.resume();resolve(res.statusCode)})
    req.on('error',reject)
    req.end(data)
  })
  if (status!==201) throw new Error('Class creation failed: '+status)
  await expect(page.getByTestId('event-class_created')).toBeVisible()
  await expect(page.getByTestId('node-session')).toHaveAttribute('data-status','success')
  await page.getByTestId('event-class_created').click()
  await expect(page.locator('.inspector')).toContainText('Class created')
  await expect(page.getByText('Isolated browser class',{exact:true})).toHaveCount(0)
  await page.getByLabel('Account',{exact:true}).click()
  await page.getByRole('button',{name:'Sign out'}).click()
  await expect(page.locator('.banner')).toContainText('Operator access required')
  await expect(page.locator('.event-row')).toHaveCount(0)
  await page.getByRole('button',{name:'Demo',exact:true}).click()
  await expect(page.getByTestId('event-detected')).toBeVisible()
  await expect(page.getByTestId('event-class_created')).toHaveCount(0)
  console.log('Browser verified Admin OTP, secure cross-origin cookies, real class event through SSE, logout, and Demo separation.')
} finally {
  await browser?.close()
  await frontend.close()
}
