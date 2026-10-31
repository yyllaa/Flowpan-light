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
import DialogBox from '../../components/dialogBox.vue'
import UploadAttach from "@/components/upload-attach.vue";

const defaultForm = {
    app_id: '',
    app_type: '1',
    name: '',
    logo_key: '',
    logo_url: '',
    app_desc: '',
    scope: '',
    target_user_scale: '',
    request_freq: '',
    redirect_domain: '',
}

const validateFields = [
    {
        key: 'name',
        label: '应用名称',
    },
    {
        key: 'app_desc',
        label: '应用描述',
    },
    {
        key: 'logo_key',
        customError: '请上传应用logo',
        customValid: (val) => {
            return String(val).trim() != ''
        }
    },
    {
        key: 'redirect_domain',
        label: '应用域名',
    },
    {
        key: 'target_user_scale',
        label: '预计接口覆盖用户量',
    },
    {
        key: 'request_freq',
        label: '预计每日调用次数',
    },
    {
        key: 'scope',
        customError: '请选择接口',
        customValid: (val) => {
            return String(val).trim() != ''
        }
    },
]

export default {
    props: ['metaData'],
    data() {
        return {
            formData: {
                ...defaultForm,
            },
            result: {
                is_new: false,
                appid: '',
                app_key: '',
                app_secret: '',
                name: '',
            }
        };
    },
    computed: {
        title() {
            return this.formData.app_id ? '修改应用' : '创建应用'
        },
        metaToList() {
            return function (key) {
                const metaRaw = lodash.get(this.metaData, key, {})
                if (metaRaw && lodash.isObject(metaRaw)) {
                    return Object.keys(metaRaw).map(k => ({ value: metaRaw[k], key: k }))
                }
                return [];
            }
        },
        appScopesList() {
            return (this.formData.scope || '').split(',').filter(i => !!i)
        },
        isScopeChecked() {
            return function (scope) {
                return this.appScopesList.includes(scope);
            }
        }
    },
    mounted() {
    },
    methods: {
        add() {
            this.formData = {
                ...defaultForm,
            }
            this.$refs.dialog.show();
        },
        edit(obj) {
            this.formData = {
                ...defaultForm,
                ...obj,
            }
            this.$refs.dialog.show();
        },
        close() {
            this.$refs.dialog.close();
        },
        closeSuccessDg() {
            this.result.app_secret = '';
            this.$refs.success_dg.close();
        },
        submit() {
            const rel = validateFields.reduce((ans, item) => {
                if (!ans) return ans;
                if (item.customValid) {
                    if (!item.customValid(this.formData[item.key])) {
                        $.alertTip(item.customError);
                        return ans && false;
                    }
                    return ans;
                } else if (!String(this.formData[item.key] || '').trim()) {
                    $.alertTip(`请填写${item.label}`);
                    return ans && false;
                } else {
                    return ans;
                }
            }, true)
            if (!rel) return;

            // fixScope
            const availableScopes = this.metaToList('scope').map(item => item.key)
            this.formData.scope = this.appScopesList.filter(i => availableScopes.includes(i)).join(',');

            this.$api({
                url: '//passportapi.115.com/app/1.0/web/1.0/user/saveApp',
                method: 'post',
                data: {
                    ...this.formData
                }
            }).then((resp) => {
                if (resp.state) {
                    this.result = lodash.get(resp, 'data', {});
                    this.close();
                    this.$emit('refresh')
                    if (this.result.is_new) {
                        this.$refs.success_dg.show();
                    } else {
                        $.successTip('已提交审核');
                    }
                }
            }).catch(e => {
                $.alertTip(e.message || '网络异常，请重试')
            })
        },
        handleCheckedChange(scope) {
            if (this.isScopeChecked(scope)) {
                this.formData.scope = this.appScopesList.filter(i => i != scope).join(',');
            } else {
                this.formData.scope = [this.appScopesList, scope].join(',')
            }
            console.log(this.appScopesList,'this.appScopesList')
        },
        uploadLogo() {
            this.$refs.upload_dg.startUpload();
        },
        handleUploadSuccess(files) {
            if (files.length > 0) {
                const fileInfo = files[0].data;
                const imgInfo = files[0].img_info;
                this.formData.logo_url = fileInfo.thumb_url;
                this.formData.logo_key = `${imgInfo.oss_bucket}_${imgInfo.oss_object}`
            }
        },
        copySecret() {
            const copyText = `应用名称：${this.result.name}\nAppID：${this.result.app_id}\nAppKey：${this.result.app_key}\nAppSecret：${this.result.app_secret}`
            const $cipt = $('<textarea style="position: absolute;left: -999px;top: -999px;"><textarea>');
            $(document.body).append($cipt);
            $cipt.val(copyText).trigger('select');
            document.execCommand('copy',false,null);
            $cipt.remove();
            $.successTip('复制成功');
        },
        resetSecret(app_id) {
            top.Core.Message.Confirm({
                title: '重置密钥',
                text: '确定要重置此应用的密钥吗？<br /><span style="color:gray">重置成功后则立即生效</span>',
                callback: (r) => {
                    if (r) {
                        this.$api({
                            url: '//passportapi.115.com/app/1.0/web/1.0/user/resetAppSecret',
                            method: 'post',
                            data: {
                                app_id: app_id,
                            }
                        }).then((resp) => {
                            if (resp.state) {
                                this.result = {
                                    ...lodash.get(resp, 'data', {}),
                                    is_new: false,
                                };
                                this.$refs.success_dg.show();
                            }
                        }).catch(e => {
                            $.alertTip(e.message || '网络异常，请重试')
                        })
                    }
                }
            });
        }
    },
    filters: {},
    components: {
        UploadAttach,
        DialogBox
    },
    watch: {
        'formData.redirect_domain'(){
            this.formData.redirect_domain = this.formData.redirect_domain.replace('，', ',');
        }
    }
}
