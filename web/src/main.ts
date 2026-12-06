import { createApp } from 'vue'
import './style.css'
import App from './App.vue'
import { followOtherTabs } from './lib/sessionSync'
import { router } from './router'

followOtherTabs()

createApp(App).use(router).mount('#app')
