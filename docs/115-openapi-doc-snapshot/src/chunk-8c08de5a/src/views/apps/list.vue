//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//

import lodash from 'lodash';
import pager from '../../components/pagination.vue';
import AppEditDialog from "@/views/apps/app_edit.vue";
import UploadAttach from "@/components/upload-attach.vue";
export default {
    props: [],
    data() {
        return {
            loaded: false,
            respData: {},
            pageData: {
                start:0,
                page: 1,
                pageSize:15,
                total: 0,
                size: 7  // 分页按钮数量
            }
        };
    },
    computed: {
        listData() {
            return lodash.get(this.respData, 'list', [])
        },
        metaData() {
            return lodash.get(this.respData, 'meta', {})
        },
        listMeta() {
            return function (key) {
                return lodash.get(this.respData, `meta.${key}`)
            }
        },
        textFromMeta() {
            return function (typeKey, value) {
                const types = this.listMeta(typeKey)
                if (types) {
                    return types[value] || ''
                }
                return ''
            }
        },
        appScopesText() {
            return function(scopeText) {
                const scopes = (scopeText || '').split(',').filter(i => !!i);
                if (scopes.length) {
                    return scopes.map((s, i) => `${i+1}、${this.textFromMeta('scope',s)}`).join('&nbsp;')
                }
                return ''
            }
        },
        statusIcon() {
            return function (s) {
                const icons = {0: "ist-dontstart", 1: "ist-success", 2: "ist-failure", 3: "ist-analysis", 4: " ist-analysis", 5: "ist-failure"};
                return icons[s] || 'ist-dontstart'
            }
        }
    },
    mounted() {
        this.getAppsList()
    },
    methods: {
        getAppsList() {
            this.$api({
                url: '//passportapi.115.com/app/1.0/web/1.0/user/getAppList',
                params: {
                    limit: this.pageData.pageSize,
                    offset: this.pageData.start
                }
            }).then((resp) => {
                this.loaded = true;
                this.respData = lodash.get(resp, 'data') || {}
                this.pageData.total =  lodash.get(resp, 'data.count', 0)
            }).catch(e => {
                this.loaded = false;
                $.alertTip(e.message || '网络异常，请重试')
            })
        },
        handlePageChange(p) {
            this.pageData.start = this.pageData.pageSize*(p - 1);
            this.getAppsList();
        },
        createApp() {
            this.$refs.app_edit.add();
        },
        editApp(app) {
            this.$refs.app_edit.edit(app);
        },
        resetSecret(app) {
            this.$refs.app_edit.resetSecret(app.app_id);
        }
    },
    filters: {
        formatTime(v) {
            if(!v) {
                return '';
            }
            return oofUtil.date.formatPhpTimespan(v, true, true);
        },
        truncateText(v, len) {
            return lodash.truncate(v, {length: len})
        }
    },
    components: {
        UploadAttach,
        AppEditDialog,
        pager,
    },
}
