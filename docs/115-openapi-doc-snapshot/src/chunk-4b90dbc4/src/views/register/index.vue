//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//

import DialogBox from "@/components/dialogBox.vue";
import { localStorageKeys } from './constatns';
import Vuex from "vuex";
import lodash from 'lodash';

export default {
    props: [],
    data() {
        return {
            loaded: false,
            verifyType: 1, // 1 -企业 2-个人
            isFirstVerify: true,
            stepBar: [
                { key: 'register_agreement', name: '签署协议' },
                { key: 'register_apply', name: '入驻资料填写' },
                { key: 'register_verify', name: '提交认证信息' },
                { key: 'register_done', name: '完成入驻申请' },
            ],
            updateOnly: oofUtil.getQueryParamByKey('update_only') == 1,
        };
    },
    computed: {
        isLogined() {
            return !!this.USER_ID;
        },
        currentStep: function () {
            return this.stepBar.findIndex(item => item.key === this.$route.name);
        },
        finishedSteps: function () {
            return function (index) {
                return this.currentStep > index;
            }
        },
        ...Vuex.mapState(['openPlatformStatus'])
    },
    methods: {
        selectRegisterType(type) {
            this.verifyType = type;
            this.saveVerifyTypeToLocal();
            this.$refs.type_dialog.close()
            this.$router.push({
                name: 'register_apply'
            })
        },
        saveVerifyTypeToLocal() {
            localStorage.setItem(localStorageKeys.verifyType, this.verifyType);
        },
        loadVerifyTypeFromLocal() {
            const typeFromServer = lodash.get(this.openPlatformStatus, 'type', 0)
            if (typeFromServer != 1 && typeFromServer != 2) {
                this.verifyType = parseInt(localStorage.getItem(localStorageKeys.verifyType) || 1) || 1;
            } else {
                this.verifyType = typeFromServer;
            }
        },
        initPage() {
            if (!this.openPlatformStatus.loaded) return;
            const st = lodash.get(this.openPlatformStatus, 'status', 0);
            if (st != 0) {
                this.getApplyInfo().then((payload) => {
                    this.loaded = true;
                });
            } else {
                this.loaded = true;
            }
            if (st == 5) {
                this.$router.push({
                    name: 'register_verify'
                })
            } else {
                // const hasChoice = !!localStorage.getItem(localStorageKeys.verifyType);
                // if (this.openPlatformStatus.status == 0 && !hasChoice) {
                //     this.$nextTick(() => {
                //         this.$refs.type_dialog.show();
                //     })
                // }
            }
            this.loadVerifyTypeFromLocal();
        },
        ...Vuex.mapActions(['getApplyInfo'])
    },
    created() {

    },
    mounted() {
        this.initPage();
    },
    filters: {},
    components: {DialogBox},
    watch: {
        'openPlatformStatus.loaded'() {
           this.initPage();
        }
    }
}
