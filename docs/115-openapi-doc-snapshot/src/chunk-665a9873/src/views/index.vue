//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//

import Vuex from 'vuex'
import verify from "@/views/register/verify.vue";
import {enumPersonalCertType} from "@/views/register/constatns";
import lodash from 'lodash';

export default {
    props: [],
    data() {
        return {
            loaded: false,
            infoLoaded: false,
            // isBetaUser: false,
            USER_ID: window.USER_ID,
            isShowPrivacyInfo: false,
        };
    },
    computed: {
        verify() {
            return verify
        },
        isLogined() {
            return !!this.USER_ID;
        },
        applyStatus() {
            return lodash.get(this.openPlatformStatus, 'status', 0)
        },
        rejectReason() {
            return lodash.get(this.openPlatformStatus, 'reject_remark', '')
        },
        safeImage() {
            return function (key) {
                if (!key) return '';
                return `//aq.115.com/index/image?key=${key}`
            }
        },
        idImgList() {
            const idImg = String(lodash.get(this.verifyInfo, 'id_img_key', '')).split(',').filter(i => !!i);
            return idImg.map(item => this.safeImage(item));
        },
        ...Vuex.mapState(['openPlatformStatus', 'currentUserInfo', 'applyInfo', 'verifyInfo', 'isNeedCert'])
    },
    methods: {
        formatExpireTime(expireTime) {
            if(!expireTime) {
                return '';
            }
            if(expireTime == 1) {
                return '长期有效'
            } else {
                return oofUtil.date.formatPhpTimespan(expireTime, "yyyy年MM月dd日");
            }
        },
        gotoAgreement() {
            this.$router.push({
                name: 'register_agreement',
            })
        },
        gotoApply() {
            this.$router.push({
                name: 'register_apply',
                query: {
                    update_only: 1,
                }
            })
        },
        gotoVerify(updateOnly) {
            this.$router.push({
                name: 'register_verify',
                query: {
                    update_only: updateOnly ?  1 : 0,
                }
            })
        },
        jumpCheck() {
            if (this.isNeedCert) return '';
            const st = lodash.get(this.openPlatformStatus, 'status', 0);
            if (st == 5) {
                this.$router.push({
                    name: 'register_verify'
                })
            } else if (st == 0) {
                this.$router.push({
                    name: 'register_agreement'
                })
            }
        },
        ...Vuex.mapActions(['getCurrentUserInfo']),
        hideNameWithPrivacy(v) {
            if (this.isShowPrivacyInfo) {
                return v;
            }
            if (!v || v.length < 2) return v;
            return `${v.slice(0, 1)}${'*'.repeat(v.length - 1)}`;
        },
        hidePhoneNumberWithPrivacy(v) {
            if (this.isShowPrivacyInfo) {
                return v;
            }
            if (!v || v.length < 7) return v;
            return `${v.slice(0, 3)}***${v.slice(-4)}`;
        },
        hideIdNumberWithPrivacy(v) {
            if (this.isShowPrivacyInfo) {
                return v;
            }
            if (!v || v.length < 8) return v;
            return `${v.slice(0, 4)}***${v.slice(-4)}`;
        },
        corpUsccWithPrivacy(v) {
            if (this.isShowPrivacyInfo) {
                return v;
            }
            if (!v || v.length < 8) return v;
            return `${v.slice(0, 4)}***${v.slice(-4)}`;
        }
    },
    mounted(){
        if (window.USER_ID) {
            // const applyId = lodash.get(this.openPlatformStatus, 'apply_id', 0);
            // const st = lodash.get(this.openPlatformStatus, 'status', 0);
            // if (this.isNeedCert) {
            //     this.isBetaUser = true;
            // }
            this.loaded = true;
            this.jumpCheck();
        }
    },
    filters: {
        formatDate(v) {
            if(!v) {
                return '';
            }
            return oofUtil.date.formatPhpTimespan(v, "yyyy年MM月dd日");
        },
        personalCertType(v) {
            if (!v) return '';
            const item = enumPersonalCertType.find(item => item.value == v)
            if (item) return item.label;
            return '身份证';
        },
    },
    components: {},
    watch: {
        // 'openPlatformStatus.loaded'() {
        //     this.jumpCheck()
        // }
    }
}
