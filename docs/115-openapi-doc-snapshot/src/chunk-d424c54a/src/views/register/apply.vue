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

import {
    defaultForm,
    commonField,
    applyFields,
    localStorageKeys,
    commonVerifyPersonalField,
    commonVerifyCompanyField
} from './constatns';
import Vuex from "vuex";
import lodash from 'lodash';

export default {
    props: [],
    data() {
        return {
            postForm: {
                ...defaultForm
            },
            verifyType: 1, // 1-企业，2-个人
            updateOnly: oofUtil.getQueryParamByKey('update_only') == 1,
            storeLoaded: false,
        };
    },
    computed: {
        formFieldsFiltered() {
            const vFields = applyFields[this.verifyType] || [];
            return commonField.filter(item => vFields.includes(item.key));
        },
        ...Vuex.mapState(['openPlatformStatus', 'applyInfo', 'isNeedCert'])
    },
    methods: {
        handleBack() {
           this.$router.push({ name: 'register_agreement' })
        },
        handleNext() {
            const rel = this.formFieldsFiltered.reduce((ans, item) => {
                if (!ans) return ans;
                if (item.required && !this.postForm[item.key]) {
                    $.alertTip(`${item.label}为空`);
                    return ans && false;
                } else {
                    return ans;
                }
            }, true)
            if (!rel) return;
            if (this.updateOnly) {
                this.submitApply(this.postForm)
            } else {
                this.saveFormToLocal();
                this.$router.push({
                    name: 'register_verify'
                })
            }
        },
        submitApply(postForm) {
            const url = this.verifyType == 1 ? 'user/applyCorpDev' : 'user/applyPersonalDev'
            this.$api({
                url: `//passportapi.115.com/app/1.0/web/1.0/${url}` ,
                method: 'post',
                data: postForm
            }).then(data => {
                if(data.state) {
                    localStorage.removeItem(localStorageKeys.applyForm);
                    this.$router.push({
                        name: 'register_done',
                        query: {
                            update_only: this.updateOnly ? undefined : '1'
                        }
                    })
                } else {
                    $.alertTip(data.message);
                }
            }).catch(e => {
                $.alertTip(e.message || '网络异常，请重试')
            })
        },
        pickVerifyData() {
            let formData = {};
            if (this.applyInfo) {
                commonField.forEach(item => {
                    if (item.onRestore) {
                        formData = {
                            ...formData,
                            ...item.onRestore(this.applyInfo)
                        };
                    } else {
                        formData[item.key] = this.applyInfo[item.key];
                    }
                });
            }
            return formData;
        },
        saveFormToLocal() {
            if (!this.storeLoaded) return;
            localStorage.setItem(localStorageKeys.applyForm, JSON.stringify(this.postForm));
        },
        loadFormToLocal() {
            const st = lodash.get(this.openPlatformStatus, 'status', 0);
            const typeFromServer = lodash.get(this.openPlatformStatus, 'type', 0)
            if (typeFromServer != 1 && typeFromServer != 2) {
                this.verifyType = parseInt(localStorage.getItem(localStorageKeys.verifyType) || 1) || 1;
            } else {
                this.verifyType = typeFromServer;
            }
            const formRaw = localStorage.getItem(localStorageKeys.applyForm) || '';
            let formJSON = null;
            if (!formRaw) {
                if (st == 2 || st == 8 || this.isNeedCert || this.updateOnly) {
                    // 尝试从已认证数据中获取
                    formJSON = this.pickVerifyData();
                }
            } else {
                // 本地有数据直接用本地数据
                try {
                    formJSON = JSON.parse(formRaw);
                } catch (e) {}
            }
            if (formJSON) {
                this.postForm = {
                    ...this.postForm,
                    ...formJSON,
                }
            }
            this.$nextTick(() => {
                this.storeLoaded = true;
            })
        }
    },
    mounted() {
        if (lodash.get(this.openPlatformStatus, 'status', 0) == 5) {
            this.$router.push({
                name: 'register_verify'
            })
            return;
        }
        this.loadFormToLocal();
    },
    filters: {},
    watch: {
        postForm:{
            deep: true,
            handler: function() {
                this.saveFormToLocal()
            }
        },
    }
}
