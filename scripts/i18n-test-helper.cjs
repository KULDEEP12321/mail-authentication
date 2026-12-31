// Loads assets/js/i18n.js into a test's vm context, so code that writes
// dates and numbers through kuldeepDates, kuldeepNumber and kuldeepT can run.
const fs = require('node:fs')
const path = require('node:path')
const vm = require('node:vm')

const source = fs.readFileSync(path.join(__dirname, '../assets/js/i18n.js'), 'utf8')

module.exports = function loadI18n(context, locale = 'en', dateFormat = 'auto', timeFormat = 'auto', weekStart = '1') {
  const messages = JSON.parse(fs.readFileSync(path.join(__dirname, '../internal/i18n/locales/' + locale + '.json'), 'utf8'))
  const window = { KULDEEP_I18N: { locale, messages } }
  vm.runInContext(source, vm.createContext({ window, document: { currentScript: { dataset: { dateFormat, timeFormat, weekStart } } }, Intl, Date }))
  for (const name of ['kuldeepT', 'kuldeepTn', 'kuldeepDates', 'kuldeepNumber', 'kuldeepLocale']) {
    context[name] = window[name]
    if (context.window) context.window[name] = window[name]
  }
  return context
}
