import Vue from 'vue'
import Vuex from 'vuex'
import {apiCall} from "@/utils/api_client";
import lodash from 'lodash';

Vue.use(Vuex)

let store = new Vuex.Store({
    state: {
        openPlatformStatus: {
            loaded: false,
            status: 0,         //状态：0.未提交; 1.审核通过; 2.审核失败; 3.入驻申请审核中; 4.认证审核中;
            reject_remark: ''
        },
        currentUserInfo: null,
        withCommonHeader: true,
        withSearchNav: false,
        withLeftSide: false,
        md5SuperPassword: '',
        applyInfo: null,
        verifyInfo: null,
        isNeedCert: false,
    },
    mutations: {
        setCommonHeader(state, flag) {
            state.withCommonHeader = flag
        },
        setSearchNav(state, flag) {
            state.withSearchNav = flag
        },
        setLeftSide(state, flag) {
            state.withLeftSide = flag;
        },
        setMd5SuperPassword(state, code) {
            state.md5SuperPassword = code;
        },
        setOpenPlatformStatus(state, status) {
            state.openPlatformStatus = status;
        },
        setCurrentUserInfo(state, userInfo) {
            state.currentUserInfo = userInfo;
        },
        setApplyInfo(state, info) {
            state.applyInfo = info;
        },
        setVerifyInfo(state, info) {
            state.verifyInfo = info;
        },
        setIsNeedCert(state, info) {
            state.isNeedCert = info;
        },
    },
    actions: {
        getOpenPlatformStatus({commit}) {
            return new Promise((resolve, reject) => {
                apiCall({
                    url: '//passportapi.115.com/app/1.0/web/1.0/user/getOpenAppliedStatus'
                }).then(res => {
                    if (res.state) {
                        commit('setOpenPlatformStatus', {
                            ...res.data,
                            loaded: true,
                        });
                        resolve(res);
                    } else {
                        reject(res.message);
                    }
                }).catch(err => {
                    reject(err);
                });
            })
        },
        getCurrentUserInfo({commit}) {
            return new Promise((resolve, reject) => {
                if (!window.USER_ID) {
                    resolve(false);
                    return;
                }
                apiCall({
                    url: `//my.115.com/proapi/3.0/index.php?method=user_info&uid=${window.USER_ID}`
                }).then(res => {
                    if (res.state) {
                        commit('setCurrentUserInfo', res.data);
                        resolve(true);
                    } else {
                        reject(res.message);
                    }
                }).catch(err => {
                    reject(err);
                });
            })
        },
        getApplyInfo({commit}) {
            return Promise.all([
                new Promise((resolve, reject) => {
                    apiCall({
                        url: `//passportapi.115.com/app/1.0/ios/36.0/user/getUserApplyInfo`
                    }).then(res => {
                        if (res.state) {
                            commit('setApplyInfo', lodash.get(res, 'data.type') == 2 ? lodash.get(res.data, 'personal_info') : lodash.get(res.data, 'corp_info'));
                            resolve(true);
                        } else {
                            resolve(false)
                        }
                    }).catch(err => {
                        resolve(false)
                    });
                }),
                new Promise((resolve, reject) => {
                    apiCall({
                        url: `//passportapi.115.com/app/1.0/web/1.0/user/getOpenCertInfo`
                    }).then(res => {
                        if (res.state) {
                            commit('setVerifyInfo', res.data);
                            resolve(true);
                        } else {
                            resolve(false)
                        }
                    }).catch(err => {
                        resolve(false)
                    });
                }),
                new Promise((resolve, reject) => {
                    apiCall({
                        url: `//passportapi.115.com/app/1.0/ios/36.0/user/needCertCheck`
                    }).then(res => {
                        if (res.state) {
                            commit('setIsNeedCert', !!res.data.is_need_cert)
                            resolve(!!res.data.is_need_cert);
                        } else {
                            resolve(false);
                        }
                    }).catch(err => {
                        resolve(false);
                    });
                }),
            ])
        },
    },
    modules: {}
})


export default store;