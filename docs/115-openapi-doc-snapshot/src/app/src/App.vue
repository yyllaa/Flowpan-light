//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//

import Vuex from 'vuex';
import {Fragment} from 'vue-fragment';
import topHeader from '@/components/commonHeader/header'
import leftSide from '@/components/commonHeader/leftSide'
import subTopNav from '@/components/commonHeader/subTopNav'
import searchNav from '@/components/commonHeader/searchNav'
import fake from './fake.vue';
import lodash from 'lodash';
export default {
    name: 'App',
    data() {
        return {
            USER_ID: window.USER_ID,
            loaded: false,
            isSearchPage: false,
            currentKey: "open",
        }
    },
    components: {
        fake,
        Fragment,
        topHeader,
        leftSide,
        subTopNav,
        searchNav,
    },
    computed: {
        ...Vuex.mapState(['withCommonHeader', 'withSearchNav', 'withLeftSide']),
    },
    watch: {
        '$route'(to, from) {
            let toSearch = to.name == 'search'
            this.$store.commit('setLeftSide', !toSearch);
            this.$store.commit('setSearchNav', toSearch);
            this.isSearchPage = toSearch;
        }
    },
    methods: {
        ...Vuex.mapActions(['getOpenPlatformStatus', 'getApplyInfo', 'getCurrentUserInfo']),
        matchRoute() {
            const routeMatch = this.$router.match(location.pathname);
            if (routeMatch && routeMatch.meta && routeMatch.meta.currentKey) {
                this.currentKey =  routeMatch.meta.currentKey || 'open';
            }
        },
        reqLogin(cb) {
            if (!this.isLogined) {
                const scriptUri = '//cdnassets.115.com/??ajax/bridge.js,oofUtil/stringHelper.js,security/sha1.js,oofUtil/validate.js,login/login-api.js,login/box_login/box-login.js,plug/emojiFont/emoji.js,security/jsencrypt.js?v=1';
                const _ = function() {
                    top.oofUtil.login.boxLogin.show((rs) => {
                        if (rs && rs.data) {
                            cb && cb();
                        }
                    });
                };
                if (!top.oofUtil.login || !top.oofUtil.login.boxLogin) {
                    top.$.getScript(scriptUri, _);
                } else {
                    _();
                    $("#js-box_login_close").hide();
                }
                return false;
            }
            return true;
        },
    },
    mounted() {

    },
    created() {
        if (window.USER_ID) {
            this.getOpenPlatformStatus().then(res => {
                this.getApplyInfo().then((res) => {
                    this.loaded = true;
                    this.getCurrentUserInfo();
                }).catch(e => $.alertTip(e.message));

            }).catch(e => $.alertTip(e.message));
        }else {
            this.reqLogin(() => {location.reload();})
        }
        this.matchRoute();
        top.window.OPEN_PLATFORM_LEFT_MENU_CURRENT_KEY = () => {
            // 向左侧栏注册当前页面所属模块
            return this.currentKey ;
        }
        if (location.pathname == '/search') {
            this.isSearchPage = true;
            this.$store.commit('setSearchNav', true);
            this.$store.commit('setLeftSide', false);
        } else {
            this.$store.commit('setSearchNav', false);
            this.$store.commit('setLeftSide', true);
        }
    },
}
