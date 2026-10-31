import Vue from 'vue'
import VueRouter from 'vue-router'
import store from '@/store/index'
import oofUtil from "../../tests/unit/oofUtil/oofUtil";

Vue.use(VueRouter)

const routes = [
    {
        path: '/',
        name: 'index',
        component: () => import('../views/index.vue')
    },
    {
        path: '/apps',
        name: 'apps',
        component: () => import('../views/apps/list.vue'),
        meta: {
            currentKey: 'apps'
        }
    },
    {
        path: '/developer-doc',
        name: 'developer_doc',
        component: () => import('../views/developerDoc/index.vue'),
        meta: {
            currentKey: 'developer-doc'
        }
    },
    {
        path: '/register',
        name: 'register',
        component: () => import('../views/register/index.vue'),
        children: [
            {
                path: 'agreement',
                name: 'register_agreement',
                component: () => import('../views/register/agreements.vue'),
            },
            {
                path: 'apply',
                name: 'register_apply',
                component: () => import('../views/register/apply.vue'),
            },
            {
                path: 'verify',
                name: 'register_verify',
                component: () => import('../views/register/verify.vue'),
            },
            {
                path: 'done',
                name: 'register_done',
                component: () => import('../views/register/done.vue'),
            },
        ]
    },
];


const router = new VueRouter({
    mode: 'history',
    base: '/',
    routes
});
router.beforeEach((to, from, next) => {
    if (to.meta.needSuperPassword) {
        if (store.state.md5SuperPassword) {
            next()
        } else {
            document.getElementById('js_supper_box').style.display = '';
            oofUtil.plug.checkSuperpwd((data, json, md5_code) => {
                document.getElementById('js_supper_box').style.display = 'none';
                if (data === false) {
                    //未设置安全密钥 提示设置安全密钥 关闭了验证弹层
                    //页面刷新 初始化 校验失败回首页
                    if (from.name === null) {
                        next({
                            name: 'index'
                        })
                    }
                } else if (json.state) {
                    store.state.md5SuperPassword = md5_code;
                    next();
                } else {
                    $.alertTip(json.message || json.error);
                    //页面刷新 初始化 校验失败回首页
                    if (from.name === null) {
                        next({
                            name: 'index'
                        })
                    }
                }
            }, {pageWarp: '#js_supper_box'})
        }
    } else {
        next()
    }

});

export default router
