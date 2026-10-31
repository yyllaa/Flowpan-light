import Vue from 'vue'
import App from './App.vue'
import router from './router'
import store from './store'
import {apiCall} from "./utils/api_client";
// import ElementUI from 'element-ui';
import './assets/css/developer.css';

Vue.config.productionTip = false;

//全局注册/$api方法
Vue.prototype.$api = apiCall;
Vue.prototype.$bus=new Vue();


new Vue({
  router,
  store,
  render: h => h(App)
}).$mount('#app');
