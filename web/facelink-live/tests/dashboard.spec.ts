import { expect, test, type Page } from '@playwright/test'

async function runScenario(page:Page,index:number) {
  await page.getByLabel('Scenario',{exact:true}).selectOption(String(index))
  await page.getByLabel('Playback speed').selectOption('4')
  await page.getByRole('button',{name:'Play',exact:true}).click()
  await expect(page.getByRole('button',{name:'Play',exact:true})).toBeVisible({timeout:6000})
}

test('production map, branding, navigation and inspection', async ({page}) => {
  const errors:string[] = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', line => { if (line.type()==='error') errors.push(line.text()) })
  await page.goto('/')
  await expect(page).toHaveTitle('FaceLink Live — System Visualizer')
  await expect(page.locator('.brand img')).toHaveJSProperty('naturalWidth',512)
  const favicon = await page.locator('link[rel=icon]').getAttribute('href')
  expect((await page.request.get(favicon!)).headers()['content-type']).toMatch('image/svg+xml')
  await expect(page.getByRole('heading',{name:'System Overview'})).toBeVisible()
  await expect(page.getByRole('heading',{name:'System Flow'})).toBeVisible()
  await expect(page.getByLabel('Trace demo-run-01')).toContainText('7 events')
  await expect(page.getByLabel('ESP32-S3 to Go Backend over LAN')).toHaveCount(1)
  await expect(page.locator('[data-testid="rf__edge-camera--api"]')).toHaveCount(0)
  await expect(page.locator('.graph-card')).toHaveCount(11)
  await expect.poll(async () => page.locator('.graph-card').evaluateAll(cards => {
    const bounds = cards[0].closest('.canvas')!.getBoundingClientRect()
    return cards.every(card => {
      const b = card.getBoundingClientRect()
      return b.top >= bounds.top && b.bottom <= bounds.bottom && b.left >= bounds.left && b.right <= bounds.right
    })
  })).toBe(true)
  const time = page.getByTestId('event-detected').locator('time')
  const at = (await time.getAttribute('datetime'))!
  await page.getByLabel('Activity time zone').selectOption('wib')
  await expect(time).toHaveText(new Intl.DateTimeFormat('en-GB',{timeZone:'Asia/Jakarta',hour:'2-digit',minute:'2-digit',second:'2-digit'}).format(new Date(at)))
  const zoom = page.getByLabel('Zoom level')
  await expect.poll(async () => Number.parseInt((await zoom.textContent())!)).toBeLessThan(100)
  const beforeZoom = await zoom.textContent()
  await page.getByRole('button',{name:'Zoom in',exact:true}).click()
  await expect(zoom).not.toHaveText(beforeZoom!)
  await page.getByRole('button',{name:'Fit view'}).click()
  await expect(zoom).toHaveText(beforeZoom!)
  await page.getByRole('button',{name:'Toggle minimap'}).click()
  await expect(page.locator('.react-flow__minimap')).toHaveCount(0)
  await page.getByRole('button',{name:'Toggle minimap'}).click()
  await expect(page.locator('.react-flow__minimap')).toBeVisible()
  const camera = page.getByTestId('node-camera')
  const beforeDrag = (await camera.boundingBox())!
  await page.mouse.move(beforeDrag.x+40,beforeDrag.y+22)
  await page.mouse.down()
  await page.mouse.move(beforeDrag.x+78,beforeDrag.y+42,{steps:7})
  await page.mouse.up()
  expect((await camera.boundingBox())!.x).toBeGreaterThan(beforeDrag.x+20)
  await page.getByRole('button',{name:'Reset layout'}).click()
  await expect.poll(async () => Math.abs((await camera.boundingBox())!.x-beforeDrag.x)).toBeLessThan(3)
  const pane = (await page.locator('.react-flow__pane').boundingBox())!
  await page.mouse.move(pane.x+25,pane.y+60)
  await page.mouse.down()
  await page.mouse.move(pane.x+66,pane.y+68,{steps:7})
  await page.mouse.up()
  expect((await camera.boundingBox())!.x).toBeGreaterThan(beforeDrag.x+20)
  await page.getByRole('button',{name:'Fit view'}).click()
  await expect.poll(async () => Math.abs((await camera.boundingBox())!.x-beforeDrag.x)).toBeLessThan(3)
  await page.getByRole('button',{name:'Expand OV5640 Camera'}).click()
  await expect(page.getByRole('button',{name:'Collapse OV5640 Camera'})).toBeVisible()
  await page.getByRole('button',{name:'Collapse OV5640 Camera'}).click()
  await camera.click()
  await page.getByText('Camera preview · DEMO').click()
  await expect(page.getByText('Synthetic target · no camera frame')).toBeVisible()
  await page.getByRole('button',{name:'Close inspector'}).click()
  await page.getByRole('button',{name:'Expand timeline'}).click()
  await expect(page.getByRole('button',{name:'Shrink timeline'})).toBeVisible()
  await page.getByRole('button',{name:'Hide timeline'}).click()
  await expect(page.getByRole('heading',{name:'Activity'})).toHaveCount(0)
  await page.getByRole('button',{name:'Activity',exact:true}).click()
  await expect(page.getByRole('heading',{name:'Activity'})).toBeVisible()
  await page.getByRole('button',{name:'Fullscreen',exact:true}).click()
  await expect(page.getByRole('button',{name:'Exit fullscreen'})).toBeVisible()
  await page.getByRole('button',{name:'Exit fullscreen'}).click()
  await expect(page.getByRole('button',{name:'Fullscreen',exact:true})).toBeVisible()
  const canvasBefore = (await page.locator('.canvas').boundingBox())!
  await page.getByRole('button',{name:'Presentation',exact:true}).click()
  expect((await page.locator('.canvas').boundingBox())!.height).toBeGreaterThan(canvasBefore.height+35)
  await expect(page.getByRole('heading',{name:'Activity'})).toHaveCount(0)
  await expect(page.getByText('DEMO DATA')).toBeVisible()
  await page.getByRole('button',{name:'Exit presentation'}).click()
  await page.getByRole('button',{name:'Live',exact:true}).click()
  await expect(page.locator('.banner[role=status]')).toContainText('Telemetry unavailable')
  await expect(page.locator('.event-row')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('playback animates observed links and attendance stops on failure', async ({page}) => {
  await page.goto('/')
  await page.getByLabel('Scenario',{exact:true}).selectOption('0')
  await page.getByRole('button',{name:'Play',exact:true}).click()
  await expect(page.locator('.flow-particle')).not.toHaveCount(0)
  await page.getByRole('button',{name:'Pause'}).click()
  const progress = await page.locator('progress').getAttribute('value')
  await expect(page.locator('progress')).toHaveAttribute('value',progress!)
  await runScenario(page,0)
  await expect(page.getByTestId('event-committed')).toBeVisible()
  await expect(page.getByTestId('event-push_received')).toBeVisible()
  await page.getByTestId('event-committed').click()
  await expect(page.locator('.inspector')).toContainText('Attendance transaction committed')
  for (const [index, stage] of [[6,'no_face'],[7,'no_match'],[8,'low_quality'],[9,'duplicate']] as const) {
    await runScenario(page,index)
    await expect(page.getByTestId(`event-${stage}`)).toBeVisible()
    await expect(page.getByTestId('event-committed')).toHaveCount(0)
    await expect(page.getByTestId('event-push_accepted')).toHaveCount(0)
  }
  await page.getByLabel('Filter events').selectOption('8')
  await expect(page.locator('.event-row')).toHaveCount(1)
  await page.getByRole('button',{name:'Focus error'}).click()
  await expect(page.locator('.inspector')).toContainText('Duplicate attendance rejected')
  await runScenario(page,13)
  await expect(page.locator('.banner[role=status]')).toContainText('Simulated backend disconnect')
})

test('remaining fixtures preserve delivery and device semantics', async ({page}) => {
  await page.goto('/')
  for (const [index,stage] of [[1,'session_open'],[2,'login'],[3,'otp_delivered'],[4,'otp_failed'],[5,'device_online'],[10,'push_received'],[11,'push_failed'],[12,'device_offline']] as const) {
    await runScenario(page,index)
    await expect(page.getByTestId(`event-${stage}`)).toBeVisible()
    if (index===4) await expect(page.getByTestId('event-otp_delivered')).toHaveCount(0)
    if (index===11) await expect(page.getByTestId('event-push_received')).toHaveCount(0)
  }
})

test('Live fixture sanitizes, deduplicates, disconnects and clears unauthorized data', async ({page}) => {
  let requests = 0
  const fixture = 'https://facelink-test.invalid/api/v1/live'
  const headers = {'access-control-allow-origin':'http://127.0.0.1:5179','access-control-allow-credentials':'true',
    'access-control-allow-headers':'Last-Event-ID, Accept'}
  await page.route(fixture+'/**', async route => {
    expect(['GET','OPTIONS']).toContain(route.request().method())
    if (route.request().method()==='OPTIONS') return route.fulfill({ status:204,headers })
    if (route.request().url().endsWith('/status')) {
      if (++requests > 1) return route.fulfill({status:401,headers})
      return route.fulfill({json:{asOf:new Date(Date.now()-100).toISOString(),metrics:{ attendanceRecorded:10 }, states:{go:'backend_ready'}, userEmail:'PRIVATE_TEST_SENTINEL'},headers})
    }
    const event = {id:'fixture-01',at:new Date().toISOString(),stage:'committed',from:'go',description:'PRIVATE_TEST_SENTINEL',metrics:{attendanceRecorded:11}}
    const message = 'event: telemetry\nid: fixture-01\ndata: '+JSON.stringify(event)+'\n\n'
    return route.fulfill({contentType:'text/event-stream',body:': heartbeat\n\n'+message+message,headers})
  })
  await page.goto('http://127.0.0.1:5179')
  await page.getByRole('button',{name:'Live',exact:true}).click()
  await expect(page.getByTestId('event-committed')).toHaveCount(1)
  await expect(page.getByText('PRIVATE_TEST_SENTINEL')).toHaveCount(0)
  await expect(page.locator('.banner[role=status]')).toContainText('Disconnected')
  await expect(page.locator('.banner[role=status]')).toContainText('Operator access required')
  await expect(page.locator('.event-row')).toHaveCount(0)
})

test('capture production dashboard', async ({page}) => {
  test.skip(!process.env.FACELINK_SCREENSHOT,'Capture path is optional')
  await page.goto('/')
  await page.evaluate(() => document.fonts.ready)
  await expect(page.getByTestId('event-detected')).toBeVisible()
  await page.screenshot({path:process.env.FACELINK_SCREENSHOT,animations:'disabled'})
})
