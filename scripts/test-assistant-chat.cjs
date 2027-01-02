const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const vm = require('node:vm')
const test = require('node:test')

test('Ask shows a pending message immediately and never replays a lost receipt', async () => {
  const source = fs.readFileSync(path.join(__dirname, '../assets/js/assistant-chat.js'), 'utf8')
  const message = '<strong>Hello</strong>'
  const prompt = { value: message, addEventListener() {} }
  const ask = {}
  const error = { hidden: true, scrollIntoView() {} }
  const text = {}
  const children = [0, 1].map(() => ({
    scrollIntoView() {},
    remove() { this.removed = true },
  }))
  const fragment = { children, querySelector: () => text }
  const log = []
  let submit, reject, requests = 0
  const form = {
    elements: { namedItem: () => prompt },
    querySelector: selector => selector.startsWith('button') ? ask : error,
    addEventListener(name, callback) { if (name === 'submit') submit = callback },
  }
  const page = {
    querySelector: selector => ({
      '#chat-form': form,
      '#chat-log': { append: node => log.push(node) },
      '#chat-pending': { content: { cloneNode: () => fragment } },
    })[selector],
  }
  vm.runInNewContext(source, {
    document: { querySelector: () => page },
    URLSearchParams,
    FormData: class { constructor() { return [['prompt', prompt.value], ['_csrf', 'token']] } },
    fetch(url, options) {
      requests++
      assert.equal(options.body.get('prompt'), message)
      assert.equal(options.headers['X-CSRF-Token'], 'token')
      return new Promise((_, fail) => { reject = fail })
    },
  })
  let prevented = 0
  const event = { preventDefault() { prevented++ } }
  const pending = submit(event)
  assert.equal(log.length, 1)
  assert.equal(text.textContent, message)
  assert.equal(prompt.value, '')
  assert.equal(ask.disabled, true)
  await submit(event)
  assert.equal(prevented, 2)
  reject(new Error('Lost response'))
  await pending
  assert.equal(requests, 1)
  assert.equal(prompt.value, message)
  assert.equal(error.hidden, false)
  assert.equal(ask.disabled, false)
  assert(children.every(child => child.removed))
})
