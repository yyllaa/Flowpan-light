import axios from 'axios';
import Qs from 'qs';

/**
 * 接口基础客户端
 * @param config
 * @param fileMode
 * @returns {Promise}
 */
export const apiCall = function (config, fileMode=false) {
    const client = fileMode ?  axios.create({
        withCredentials: true
    }) : axios.create({
        withCredentials: true,
        transformRequest: [function (data) {
            // `transformRequest` 允许在向服务器发送前，修改请求数据
            // 只能用在 'PUT', 'POST' 和 'PATCH' 这几个请求方法
            return Qs.stringify(data)
            // 结合create_headers里的内容，在这里又新增一条信息sex=man
            // 因此network中查看的结果是：name=xiaoming&age=12&sex=man
        }],
    });
    const options = {
        method: 'get',
        showLoading: false,
        noLoginRedirect: true,
        withCredentials: true,
        ...config,
    };
    let closeTip = '';
    if (options.showLoading) {
        let st = 0;
        let timer = setTimeout(function () {
            window.$ && window.$.loadTip && window.$.loadTip(typeof options.showLoading === 'string' ? options.showLoading : '加载中');
            st = +new Date;
        }, 1);

        closeTip = () => {
            clearTimeout(timer);
            window.$ && window.$.closeTip && window.$.closeTip();
            // if (st) {
            //     setTimeout(function () {
            //         window.$ && window.$.closeTip && window.$.closeTip();
            //     }, Math.max(300 + st - new Date, 0));
            // }
        }
    }

    return new Promise((resolve, reject) => {
        client(options).then(function (json) {
            options.showLoading && closeTip();
            if ((options.checkSuccess && options.checkSuccess(json.data)) || (json.data && json.data.state * 1)) {
                resolve(json.data);
            } else {
                if (config.noLoginRedirect && json.data.code === 99) {
                    return location.href = '//115.com/?mode=login'
                }
                json.data.error = json.data.message = json.data.error || json.data.message
                reject(json.data);
            }
        }).catch(e => {
            options.showLoading && closeTip();
            reject({state: false, message: '网络错误，请刷新重试',error: '网络错误，请刷新重试'})
        })
    })
};

export const buildApiCall = (config) => ({...args}) => apiCall({...config, ...args});

