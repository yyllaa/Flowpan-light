/**
 * User: linweilong(TGL)
 * Date: 2014-01-14 14:06
 */
var __uri = function(uri){
    return uri;
}
;(function(window){
    var toString = Object.prototype.toString,
    /*hasOwn = Object.prototype.hasOwnProperty,
     push = Array.prototype.push,
     slice = Array.prototype.slice,*/
        trim = String.prototype.trim,
    //indexOf = Array.prototype.indexOf,
    // Used for trimming whitespace
        trimLeft = /^\s+/,
        trimRight = /\s+$/,

        class2type = {};
    (function(){
        var arr = "Boolean Number String Function Array Date RegExp Object".split(" "),name;
        for(var i = 0;i<arr.length;i++){
            name = arr[i];
            class2type[ "[object " + name + "]" ] = name.toLowerCase();
        }
    }());
    var core_hasOwn = class2type.hasOwnProperty;



    var _type=function( obj ) {
        return obj == null ?
            String( obj ) :
            class2type[ toString.call(obj) ] || "object";
    },isFunction =function( obj ) {
        return _type(obj) === "function";
    } ,isArray = Array.isArray || function( obj ) {
        return _type(obj) === "array";
    },	isWindow = function( obj ) {
        return obj != null && obj == obj.window;

    }, isPlainObject =function( obj ) {
        // Must be an Object.
        // Because of IE, we also have to check the presence of the constructor property.
        // Make sure that DOM nodes and window objects don't pass through, as well
        if ( !obj || _type(obj) !== "object" || obj.nodeType || isWindow( obj ) ) {
            return false;
        }

        try {
            // Not own constructor property must be Object
            if ( obj.constructor &&
                !core_hasOwn.call(obj, "constructor") &&
                !core_hasOwn.call(obj.constructor.prototype, "isPrototypeOf") ) {
                return false;
            }
        } catch ( e ) {
            // IE8,9 Will throw exceptions on certain host objects #9897
            return false;
        }

        // Own properties are enumerated firstly, so to speed up,
        // if last one is own, then all properties are own.

        var key;
        for ( key in obj ) {}

        return key === undefined || core_hasOwn.call( obj, key );
    }


    var extend = function(){
        var src, copyIsArray, copy, name, options, clone,
            target = arguments[0] || {},
            i = 1,
            length = arguments.length,
            deep = false;

        // Handle a deep copy situation
        if ( typeof target === "boolean" ) {
            deep = target;
            target = arguments[1] || {};
            // skip the boolean and the target
            i = 2;
        }

        // Handle case when target is a string or something (possible in deep copy)
        if ( typeof target !== "object" && !isFunction(target) ) {
            target = {};
        }

        // extend jQuery itself if only one argument is passed
        if ( length === i ) {
            target = this;
            --i;
        }

        for ( ; i < length; i++ ) {
            // Only deal with non-null/undefined values
            if ( (options = arguments[ i ]) != null ) {
                // Extend the base object
                for ( name in options ) {
                    src = target[ name ];
                    copy = options[ name ];

                    // Prevent never-ending loop
                    if ( target === copy ) {
                        continue;
                    }

                    // Recurse if we're merging plain objects or arrays
                    if ( deep && copy && ( isPlainObject(copy) || (copyIsArray = isArray(copy)) ) ) {
                        if ( copyIsArray ) {
                            copyIsArray = false;
                            clone = src && isArray(src) ? src : [];

                        } else {
                            clone = src && isPlainObject(src) ? src : {};
                        }

                        // Never move original objects, clone them
                        target[ name ] = extend( deep, clone, copy );

                        // Don't bring in undefined values
                    } else if ( copy !== undefined ) {
                        target[ name ] = copy;
                    }
                }
            }
        }

        // Return the modified object
        return target;
    }

    var getNamespace = function(namespace,orgObj,has_parent){
        namespace =namespace.split(".");
        var obj = orgObj || window,key,parent;
        while(key = namespace.shift()){
            if(!obj[key]) return undefined;
            parent = obj;
            obj = obj[key];
        }
        if(obj && has_parent){
            return [obj,parent];
        }
        return obj;

    }

    var createNamespace = function(namespace,orgObj,object){
        namespace =namespace.split(".");
        var obj = orgObj || window,key,last = namespace.pop();
        object = object || {};
        while(key = namespace.shift()){
            if(!obj[key]) obj[key] = {};
            obj = obj[key];
        }
        if(!obj[last]) obj[last] = object;
        else extend(obj[last] , object)

        return obj[last];
    }


    function isArrayLike( obj ) {

        // Support: real iOS 8.2 only (not reproducible in simulator)
        // `in` check used to prevent JIT error (gh-2145)
        // hasOwn isn't used here due to false negatives
        // regarding Nodelist length in IE
        var length = !!obj && "length" in obj && obj.length,
            type = oofUtil.type( obj );

        if ( type === "function" || oofUtil.isWindow( obj ) ) {
            return false;
        }

        return type === "array" || length === 0 ||
            typeof length === "number" && length > 0 && ( length - 1 ) in obj;
    }


    /**
     * @namespace oofUtil
     *
     * */
    var oofUtil = createNamespace("oofUtil");

    oofUtil = extend(oofUtil,
        /** @lends oofUtil */
        {
        /**
         * 获取obj的类型
         * @param obj
         * @returns {string}
         * @function
         */
        type: _type,
        /**
         * 判断obj是否为数组
         * @param obj
         * @returns {boolean}
         * @function
         */
        isArray: isArray,
        /**
         * 是否为数字（数字字符串）
         * @param obj
         * @returns {boolean}
         */
        isNumeric: function( obj ) {
            return !isNaN( parseFloat(obj) ) && isFinite( obj );
        },
        /**
         * 是否为函数
         * @param obj
         * @returns {boolean}
         * @function
         */
        isFunction: isFunction,
        /**
         * 是否为普通对象
         * @param obj
         * @returns {boolean}
         * @function
         */
        isPlainObject:isPlainObject,
        /**
         * 是否为window对象
         * @param obj
         * @returns {boolean}
         * @function
         */
        isWindow:isWindow,
        /**
         * 创建命名空间
         * @param namespace 命名空间串
         * @param orgObj 相对对象（默认为window）
         * @param object 初始对象（默认为{}）
         * @returns {object}
         * @function
         */
        createNamespace:createNamespace,
        getNamespace:getNamespace,
        /**
         * 合并对象到第一个参数 (摘抄自jQuery)
         * @returns {*|{}}
         * @function
         */
        extend:extend,

        each: function( obj, callback ) {
            var length, i = 0;

            if ( isArrayLike( obj ) ) {
                length = obj.length;
                for ( ; i < length; i++ ) {
                    if ( callback.call( obj[ i ], i, obj[ i ] ) === false ) {
                        break;
                    }
                }
            } else {
                for ( i in obj ) {
                    if ( callback.call( obj[ i ], i, obj[ i ] ) === false ) {
                        break;
                    }
                }
            }

            return obj;
        },
        /**
         * 去除字符串两端空字符
         * @param text
         * @returns {string}
         * @function
         */
        trim: trim ?
            function( text ) {
                return text == null ?
                    "" :
                    trim.call( text );
            } :

            // Otherwise use our own trimming functionality
            function( text ) {
                return text == null ?
                    "" :
                    text.toString().replace( trimLeft, "" ).replace( trimRight, "" );
            },
        /**
         * 获取一个唯一ID
         * @param str 前缀
         * @returns {string}
         * @function
         */
        getGUID:(function () {
            var guid_id = 0;
            return function (str) {
                return (str || "") + "_" + (+new Date) + "_" + guid_id++;
            }
        }()),
        /**
         * 获取一个唯一ID
         * @param prefix
         * @param more_entropy
         * @returns {*}
         */
        uniqid : function  (prefix, more_entropy) {
            if (typeof prefix == 'undefined') {
                prefix = "";
            }

            var retId;
            var formatSeed = function (seed, reqWidth) {
                seed = parseInt(seed, 10).toString(16); // to hex str
                if (reqWidth < seed.length) { // so long we split
                    return seed.slice(seed.length - reqWidth);
                }
                if (reqWidth > seed.length) { // so short we pad
                    return Array(1 + (reqWidth - seed.length)).join('0') + seed;
                }
                return seed;
            };

            if (!this.php_js) {
                this.php_js = {};
            }
            if (!this.php_js.uniqidSeed) { // init seed with big random int
                this.php_js.uniqidSeed = Math.floor(Math.random() * 0x75bcd15);
            }
            this.php_js.uniqidSeed++;

            retId = prefix; // start with prefix, add current milliseconds hex string
            retId += formatSeed(parseInt(new Date().getTime() / 1000, 10), 8);
            retId += formatSeed(this.php_js.uniqidSeed, 5); // add seed hex string
            if (more_entropy) {
                // for more entropy we add a float lower to 10
                retId += (Math.random() * 10).toFixed(8).toString();
            }

            return retId;
        },
        /**
         * 加载一个样式文件
         * @param src
         * @param key
         * @param callback
         */
        loadCss:function(src,key,callback){
            if(oofUtil.type(key)=="function"){
                callback =key;
                key = false;
            }
            if(!key||!document.getElementById(key)){
                var link = document.createElement("link");
                link.id = key||"";
                link.rel = "stylesheet";
                link.type = "text/css";
                link.href = src;
                link.onreadystatechange = link.onload = function(e){
                    if ( !link.readyState || /loaded|complete/.test( link.readyState ) ) {
                        link.onload = link.onreadystatechange = null;
                        callback&&callback();
                    }
                }
                var $skin = document.getElementById('js_theme_skin_link');
                if($skin){
                    $skin.parentNode.insertBefore(link,$skin);
                }else{
                    document.getElementsByTagName("head")[0].appendChild(link);    
                }
                
            }else{
                callback&&callback();
            }

        },
        error: function( msg ) {
            throw new Error( msg );
        },
        /**
         * 输出信息到控制台
         * @param obj
         * @param msg
         */
        log:function(obj,msg){
            try {
                if (window.console) {
                    if (msg) {
                        console.log(obj, msg);
                    }
                    else {
                        console.log(obj);
                    }
                }
            }catch (e) {}
        },
        mLog:function(obj,msg){
            try {
                if (window.console) {
                    if (msg) {
                        console.log(obj, msg);
                    }
                    else {
                        console.log(obj);
                    }
                }
            }catch (e) {}
        }
    });

    //oofUtil.bindLabelHide
    ;(function(){
        var doms=[],labs=[],timer=null;

        /**
         * 文本框有内容的时候隐藏对应的label
         * @param domIds jquery对象   #id数组   #id逗号分隔
         * @memberOf oofUtil
         */
        oofUtil.bindLabelHide=function(domIds,labLs){
            var tmp=domIds.jquery?domIds:domIds.join?jQuery(domIds.join(",")):jQuery(domIds);

            if(labLs){
                labLs=labLs.jquery?labLs:labLs.join?jQuery(labLs.join(",")):jQuery(labLs);
                for(var i= 0,c=tmp.length;i<c;i++){
                    doms.push(tmp.eq(i));
                    labs.push(labLs.eq(i));
                }
            }else{
                tmp.each(function(){
                    var lab=jQuery("[for="+this.id+"]");
                    if(lab.length>0)
                    {
                        doms.push(jQuery(this));
                        labs.push(lab);
                    }
                });
            }

            if(!timer){
                timer=setInterval(function(){
                    for(var i= 0,c=doms.length;i<c;i++)
                    {
                        try{
                            labs[i][doms[i].val()==""?"show":"hide"]();
                        }catch(e){

                        }

                    }
                },50);
            }

        }
    }());

    //oofUtil.getQueryParams
    //oofUtil.getQueryParamByKey
    ;(function(){
        var _cache = {
            queryValues:{}
        };
        /**
         * 将地址栏查询参数转为json对象
         * @param url
         * @return {Object}
         * @memberOf oofUtil
         */
        oofUtil.getQueryParams=function(url,decode){
            if(!url) return {};
            url=url.split("#")[0];
            var us=url.split("?"),obj={},u;
            if(us.length>1){
                us=us[1].split("&");
                for(var i= 0,c=us.length;i<c;i++){
                    u=us[i].split("=");
                    obj[u[0]]=decode? decodeURIComponent(u[1]) : u[1];
                }
            }
            return obj;
        }

        /**
         * 将地址栏指定key的查询参数
         * @param key
         * @param url
         * @return {String}
         * @memberOf oofUtil
         */
        oofUtil.getQueryParamByKey=function(key,url){
            url=url||location.href;
            var obj=_cache.queryValues[url]||(_cache.queryValues[url]=oofUtil.getQueryParams(url));
            return obj[key]||"";
        }
    }());


    //oofUtil.bindSearchInputHide
    ;(function(window,undefined){
        var timer,list=[];

        function startTimer(){
            timer=setInterval(function(){
                for(var i= 0,c=list.length, d,v;i<c;i++)
                {
                    try{
                        d=list[i];
                        v= $.trim(d.ipt.val());
                        d.lab&&d.lab[v==""?"show":"hide"]();
                        d.clr&&d.clr[v==""?"hide":"show"]();
                    }catch(e){

                    }
                }
            },200);
        }

        /**
         * 绑定搜索框默认事件
         * @param callback
         * @param clearCallback
         * @memberOf oofUtil
         */
        oofUtil.bindSearchInputHide = function (opt,callback) {
            if(!opt || !opt.ipt.length) return ;
            opt.clr&&opt.clr.click(function(){
                opt.ipt.val("");
                callback&&callback();
                return false;
            })
            list.push(opt);
            if(!timer){
                startTimer();
            }
            //util.bindLabelHide("#js-search_input");
        };
    }(window));

    /**
     *
     * @param curr
     * @param pageSize
     * @param record
     * @param size
     * @returns {*}
     * @memberOf oofUtil
     */
    oofUtil.getAjaxPagerHtml=function(curr,pageSize,record,size){
        var half=~~(size/2),b,e,page, t,arr=[],i;
        curr=curr||0;
        pageSize=pageSize||20;
        b=curr-half;
        e=curr+ half;
        record=record||0;
        t=record%pageSize;
        page=parseInt(record/pageSize);
        curr=curr||1;
        if(t) page++;

        if(page<=1) return "";

        if(page<=size+4){
            b=1;
            e=page;
        }else{
            if(curr==page-half){
                b--;
            }

            if(b<1){
                b=1;
                e=b+size;
            }else if(b==3){
                b=1;
            }

            if(curr==1+half){
                e++;
            }

            if(e>page){
                e=page;
                if(b!=1)
                    b=e-size;
                if(b<1) b=1;
            }else if(e==page-2){
                e=page;
            }
        }


        if(curr!=1){
            arr.push("<a href='javascript:;' class='prev' start='"+((curr-2)*pageSize)+"'>\u4E0A\u4E00\u9875</a>");
        }else{
            arr.push("<span class='prev'>\u4E0A\u4E00\u9875</span>");
        }

        if(b!=1){
            arr.push(curr==1?"<span class='current'>1</span>":"<a href='javascript:;' start='0'>1</a>");
            if(b!=2)
                arr.push("<a href='javascript:;' start='"+((curr-size-1)*pageSize)+"'>...</a>");
        }
        for(i=b;i<=e;i++){
            arr.push(curr==i?"<span class='current'>"+i+"</span>":"<a href='javascript:;' start='"+((i-1)*pageSize)+"'>"+i+"</a>");
        }

        if(e!=page){
            if(e!=page-1)
                arr.push("<a href='javascript:;' start='"+((curr+size-1)*pageSize)+"'>...</a>");
            arr.push(curr==page?"<span class='current'>"+page+"</span>":"<a href='javascript:;' start='"+((page-1)*pageSize)+"'>"+page+"</a>");
        }
        if(curr!=page){
            arr.push("<a href='javascript:;' class='next' start='"+(curr*pageSize)+"'>\u4E0B\u4E00\u9875</a>");
        }else{
            arr.push("<span class='next'>\u4E0B\u4E00\u9875</span>");
        }
        return arr.join("");
    };

    /**
     *
     * @param curr
     * @param pageSize
     * @param record
     * @param size
     * @returns 向右对齐的新的分页结构
     * @memberOf oofUtil
     */
    oofUtil.getAjaxPagerHtml_2=function(curr,pageSize,record,size,jumpCB, _pageBox){
        var half=~~(size/2),b,e,page, t,arr=[],i;
        curr=curr||0;
        pageSize=pageSize||20;
        b=curr-half;
        e=curr+ half;
        record=record||0;
        t=record%pageSize;
        page=parseInt(record/pageSize);
        curr=curr||1;
        if(t) page++;

        if(page<=1) return "";

        // if (page <= size + 4) {
        if (page <= 9) {
            b=1;
            e=page;
        }else{
            if(curr==page-half){
                b--;
            }

            if(b<1){
                b=1;
                e=b+size;
            }else if(b==3){
                b=1;
            }

            if(curr==1+half){
                e++;
            }

            if(e>page){
                e=page;
                if(b!=1)
                    b=e-size;
                if(b<1) b=1;
            // }else if(e==page-2){
            //     e=page;
            }
        }


        if(curr!=1){
            arr.push("<a href='javascript:;' class='prev' start='"+((curr-2)*pageSize)+"'>\u4E0A\u4E00\u9875</a>");
        }else{
            arr.push("<span class='prev'>\u4E0A\u4E00\u9875</span>");
        }

        if(b!=1){
            arr.push(curr==1?"<span class='current'>1</span>":"<a href='javascript:;' start='0'>1</a>");
            if(b!=2)
                arr.push("<a href='javascript:;' start='"+(Math.round((b-1)/2)*pageSize)+"'>...</a>");
        }
        for(i=b;i<=e;i++){
            arr.push(curr==i?"<span class='current'>"+i+"</span>":"<a href='javascript:;' start='"+((i-1)*pageSize)+"'>"+i+"</a>");
        }
        if (page > 9) {
            var cbkey = oofUtil.getGUID('_page_cb');
            top.window[cbkey] = function(target_page){
                target_page = oofUtil.trim(target_page);
                if(!/^\d+$/.test(target_page)){
                    (top.window.$.alertTip||$.alertTip||alert)('请输入正确的页码');
                    return false;
                }
                if(target_page<1||target_page>page){
                    (top.window.$.alertTip||$.alertTip||alert)('输入的页码不在范围内，请重新输入');
                    return false;
                }
                if (jumpCB && typeof jumpCB == 'function') {
                    jumpCB((target_page-1) * pageSize);
                }else{
                    $('[page_key="jump_'+cbkey+'"]', _pageBox || window.document).attr('start',(target_page-1) * pageSize).click();
                }
            };

            arr.push('<input rel="page_jump" onkeydown="if(event.keyCode==13){top.window.'+cbkey+'(this.value);return false;}" type="text"/>' );
            arr.push("<a href='javascript:;' start='' page_key='jump_"+cbkey+"' style='display:none;'></a>");
        }
        if(e!=page){
            // if(e!=page-1)
            //     arr.push("<a href='javascript:;' start='"+((curr+size-1)*pageSize)+"'>...</a>");
            arr.push(curr==page?"<span class='current'>"+page+"</span>":"<a href='javascript:;' start='"+((page-1)*pageSize)+"'>"+page+"</a>");
        }else{
            if (page > 9) {
                var ipt_n = arr.pop();
                var ipt = arr.pop();
                var last_p = arr.pop();
                arr.push(ipt,ipt_n,last_p);
            }
        }
        if(curr!=page){
            arr.push("<a href='javascript:;' class='next' start='"+(curr*pageSize)+"'>\u4E0B\u4E00\u9875</a>");
        }else{
            arr.push("<span class='next'>\u4E0B\u4E00\u9875</span>");
        }
        return arr.join("");
    };

    /**
     * smarty页码转换
     * @param
     * setting:{
     *     offset:翻页偏移量,
     *     pageSize:每页数量,
     *     url_temp:跳转地址模板,
     *     page_name:跳转按钮自定义属性
     *     midCount:中间页码数量
     * }
     * @return '<div class="con"></div>'
     */
    oofUtil.getSmartyPager = function(setting){
        if (window.innerWidth > 800) {
            setting.midCount = 7
        }
        var formatmodel = function(str,model){
            for(var k in model){
                var re = new RegExp("{"+k+"}","g");
                str = str.replace(re,model[k]);
            }
            return str;
        }
        var pageCount = Math.floor(setting.total / setting.pageSize);
        var html = [];
        if(pageCount && setting.total != setting.pageSize){
            if(setting.total % setting.pageSize > 0){
                pageCount++;
            }
            var acPage = Math.floor(setting.offset / setting.pageSize);
            acPage++;

            html.push('<div class="con"><div class="page-links">');

            if(acPage == 1){
                html.push('<span class="prev">上一页</span>');
            }
            else{
                var obj = {};
                obj[setting.page_name] = (acPage - 2) * setting.pageSize;
                html.push('<a href="' + formatmodel(setting.url_temp, obj) + '" class="prev">上一页</a>');
            }

            var start = 1, end = pageCount;
            var midCount = setting.midCount || _middleCount;
            if (pageCount > 9) {//小于等于9页强制显示所有
                if(pageCount > (midCount + 2)){
                    if(acPage >= pageCount - Math.floor((midCount - 1) / 2)){
                        end = pageCount;
                        start = pageCount - midCount;
                    }
                    else{
                        start = acPage - Math.floor((midCount - 1) / 2);
                        if(start <= 1){
                            start = 2;
                        }
                        end = start + midCount - 1;
                    }
                }
            }

            if(start != 1){
                if(1 == acPage){
                    html.push('<a href="javascript:;" class="current">1</a>');
                }
                else{
                    var obj = {};
                    obj[setting.page_name] = 0;
                    html.push('<a href="'+formatmodel(setting.url_temp, obj)+'">1</a>');
                }
            }

            if(start > 2){
                var obj = {};
                obj[setting.page_name] = Math.round((start-1)/2) * setting.pageSize
                html.push('<a href="'+formatmodel(setting.url_temp,obj)+'">...</a>');
            }
            for(var i = start, len = end + 1; i < len; i++){
                if(i == acPage){
                    html.push('<a href="javascript:;" class="current">'+i+'</a>');
                }
                else{
                    var obj = {};
                    obj[setting.page_name] = (i - 1) * setting.pageSize;
                    html.push('<a href="'+formatmodel(setting.url_temp, obj)+'">'+i+'</a>');
                }
            }
            if(pageCount > 9){
                var cbkey = 'page_cb'+ +new Date();
                window[cbkey] = function(page){
                    page = $.trim(page);
                    if(!/^\d+$/.test(page)){
                        ($.alertTip||alert)('请输入正确的页码');
                        return false;
                    }
                    if(page<1||page>pageCount){
                        ($.alertTip||alert)('输入的页码不在范围内，请重新输入');
                        return false;
                    }
                    if (setting.jumpFnc && typeof setting.jumpFnc == 'function') {
                        setting.jumpFnc((page-1) * setting.pageSize);
                     return;   
                    }
                    var obj = {};
                    obj[setting.page_name] = (page-1) * setting.pageSize;
                    location.href = formatmodel(setting.url_temp, obj)
                }

                html.push('<input _url_tpl="'+setting.url_temp +'" onkeydown="if(event.keyCode==13){'+cbkey+'(this.value);return false;}" type="text"/>' )

            }

            if(end != pageCount){
                if(end == acPage){
                    html.push('<a href="javascript:;" class="current">'+end+'</a>');
                }else{
                    var obj = {};
                    obj[setting.page_name] = (pageCount - 1) * setting.pageSize;
                    html.push('<a href="'+formatmodel(setting.url_temp, obj)+'">'+pageCount+'</a>');
                }
            }else{
                if (pageCount > 9) {
                    var input = html.pop();
                    var last_page = html.pop();
                    html.push(input,last_page);
                }
            }

            if(acPage == pageCount){
                html.push('<span class="next">下一页</span>');
            }
            else{
                var obj = {};
                obj[setting.page_name] = acPage * setting.pageSize;
                html.push('<a href="'+formatmodel(setting.url_temp, obj)+'" class="next">下一页</a>');
            }

            html.push('</div></div>');
        }
        else{

        }
        return html.join(" ");
    };

    oofUtil.getDetailPager = function(maxCount, returnHtml, set){
        var href = location.href, page = oofUtil.getQueryParamByKey('page') || 1, html = '';
        var parems = oofUtil.getQueryParams(href);
        var url_arr = [];
        for(var i in parems) {
            i != 'page' && url_arr.push(i+'='+parems[i]);
        }
        href = '//yun.115.com'+location.pathname+'?'+url_arr.join('&');
        href += (url_arr.length ? '&' : '') + 'page={page}';
        if (page == 'all') {
            return '';
        }
        page = parseInt(page,10);;

        var setting = {
            offset:page,
            midCount:7,
            total:maxCount,
            pageSize:1,
            url_temp:href,
            page_name:'page'
        }
        if (set) {
            for (var i in set){
                setting[i] = set[i]
            }
        }
        var formatmodel = function(str,model){
            for(var k in model){
                var re = new RegExp("{"+k+"}","g");
                str = str.replace(re,model[k]);
            }
            return str;
        }
        var pageCount = Math.floor(setting.total / setting.pageSize);
        var html = [];
        if(pageCount && setting.total != setting.pageSize){
            if(setting.total % setting.pageSize > 0){
                pageCount++;
            }
            var acPage = setting.offset + 1;

            html.push('<div class="con"><div class="page-links">');
            if(setting.offset == 1){
                html.push('<span class="prev">上一页</span>');
            }
            else{
                var obj = {};
                obj[setting.page_name] = (setting.offset - 1) * setting.pageSize;
                html.push('<a href="' + formatmodel(setting.url_temp, obj) + '" class="prev">上一页</a>');
            }

            var start = 1, end = pageCount;
            var midCount = setting.midCount;
            if (pageCount > 9) {//小于等于9页强制显示所有
                if(pageCount > (midCount + 2)){
                    if(acPage >= pageCount - Math.floor((midCount - 1) / 2)){
                        end = pageCount;
                        start = pageCount - midCount;
                    }
                    else{
                        start = acPage - Math.floor((midCount - 1) / 2) - 1;
                        if(start <= 1){
                            start = 2;
                        }
                        end = start + midCount - 1;
                    }
                }
            }

            if(start != 1){
                if(1 == setting.offset){
                    html.push('<span href="javascript:;" class="current">1</span>');
                }
                else{
                    var obj = {};
                    obj[setting.page_name] = 1;
                    html.push('<a href="'+formatmodel(setting.url_temp, obj)+'">1</a>');
                }
            }

            if(start > 2){
                var obj = {};
                obj[setting.page_name] = Math.round(start/2) * setting.pageSize
                html.push('<a href="'+formatmodel(setting.url_temp,obj)+'">...</a>');
            }
            for(var i = start, len = end + 1; i < len; i++){
                if(i == setting.offset){
                    html.push('<span href="javascript:;" class="current">'+i+'</span>');
                }
                else{
                    var obj = {};
                    obj[setting.page_name] = i * setting.pageSize;
                    html.push('<a href="'+formatmodel(setting.url_temp, obj)+'">'+i+'</a>');
                }
            }
            if(pageCount > 9){
                var cbkey = 'page_cb'+ +new Date();
                window[cbkey] = function(page){
                    page = $.trim(page);
                    if(!/^\d+$/.test(page)){
                        ($.alertTip||alert)('请输入正确的页码');
                        return false;
                    }
                    if(page<1||page>pageCount){
                        ($.alertTip||alert)('输入的页码不在范围内，请重新输入');
                        return false;
                    }
                    if (setting.jumpFnc && typeof setting.jumpFnc == 'function') {
                        setting.jumpFnc((page-1) * setting.pageSize);
                     return;   
                    }
                    var obj = {};
                    obj[setting.page_name] = page * setting.pageSize;
                    location.href = formatmodel(setting.url_temp, obj)
                }

                html.push('<input _url_tpl="'+setting.url_temp +'" onkeydown="if(event.keyCode==13){'+cbkey+'(this.value);return false;}" type="text"/>' )

            }

            if(end != pageCount){
                if(end == setting.offset){
                    html.push('<span href="javascript:;" class="current">'+end+'</span>');
                }else{
                    var obj = {};
                    obj[setting.page_name] = pageCount  * setting.pageSize;
                    html.push('<a href="'+formatmodel(setting.url_temp, obj)+'">'+pageCount+'</a>');
                }
            }else{
                if (pageCount > 9) {
                    var input = html.pop();
                    var last_page = html.pop();
                    html.push(input,last_page);
                }
            }

            if(setting.offset == pageCount){
                html.push('<span class="next">下一页</span>');
            }
            else{
                var obj = {};
                obj[setting.page_name] = (setting.offset + 1) * setting.pageSize;
                html.push('<a href="'+formatmodel(setting.url_temp, obj)+'" class="next">下一页</a>');
            }
            var obj = {};
            obj[setting.page_name] = 'all';
            html.push('<a href="'+formatmodel(setting.url_temp, obj)+'">全文</a>');
            html.push('</div></div>');
        }
        else{

        }
        var str = '<div class="pagination">'+html.join(" ")+'</div>';
        if (returnHtml) {
            return str
        }else{
            document.write(str);
        }
        
        
    }

    oofUtil.cut = function (str,count) {
        if(str.length > count){
            return str.substring(0,count/2) + "..." + str.substring(str.length - (count/2),str.length);
        }
        return str;
    }

    //oofUtil.getIframes
    ;(function(){
        function find(win,doc){
            var $list = doc.find('iframe');
            var rs =[] ;
            $list.each(function(){
                try{
                    var w = this.contentWindow || this.window;
                    if(w==win){
                        rs=[this];
                        return false;
                    }
                    var r = find(win, jQuery(w.document));
                    if(r&& r.length){
                        r.push(this);
                        rs = r;
                        return false;
                    }
                }catch(e){}
            })
            return rs;
        }

        /**
         * 获取当前win的iframe序列
         * @param win
         * @returns {*}
         * @memberOf oofUtil
         */
        oofUtil.getIframes = function(win){
            try{
                return find(win,jQuery(top.document));
            }catch(e){

            }
        }
    }());

    //oofUtil.focusEnd
    //oofUtil.selectAll
    //oofUtil.select
    ;(function(){
        function select(ele,begin,end){
            try{
                if(ele.createTextRange){

                    var rng = ele.createTextRange();
                    rng.collapse();
                    rng.select();
    /*
                    rng.moveStart("character",begin);
                    rng.moveEnd("character",end);
    */

                    var r = (document.selection||document.getSelection()).createRange();
                    r.collapse(false);
                    r.moveStart("character", begin);//从m位开始
                    r.moveEnd("character", end);//选取n位
                    r.select();


                }else if(ele.setSelectionRange){
                    ele.setSelectionRange(begin,end);
                    ele.focus();
                }
            }catch(e){}
        }

        /**
         * 焦点定位到输入框最后
         * @method focusEnd
         * @param ele
         * @memberOf oofUtil
         */
        oofUtil.focusEnd = function(ele){
            select(ele,ele.value.length,ele.value.length)
        }
        /**
         * 选中输入框所有内容
         * @method selectAll
         * @param ele
         * @memberOf oofUtil
         */
        oofUtil.selectAll = function(ele){
            select(ele,0,ele.value.length)
        }
        /**
         * 选中输入框指定内容
         * @method select
         * @param ele
         * @param begin
         * @param end
         * @memberOf oofUtil
         */
        oofUtil.select = select;

        /**
         * 获取当前光标开始\结束位置
         * @param elem
         * @returns {*}
         * @memberOf oofUtil
         */
        oofUtil.getCursor = function(elem){
            if (elem.selectionStart !== undefined) {
                return {
                    selectionStart:elem.selectionStart,
                    selectionEnd:elem.selectionEnd
                };
            } else { //IE 6,7,8
                var range = document.selection.createRange();
                var len = range.text.length;
                range.moveStart("character", -elem.value.length);
                var start = range.text.length;
                return {
                    selectionStart:start,
                    selectionEnd:start+len
                };
            }
        }

        oofUtil.insertText = function(elem,text){
            var cur = oofUtil.getCursor(elem);
            text = text || '';
            elem.value = elem.value.substring(0, cur.selectionStart) + text + elem.value.substring(cur.selectionEnd, elem.value.length);
            select(elem,cur.selectionStart +text.length,cur.selectionStart +text.length);

        }
    }());

    //oofUtil.param
    ;(function(){
        /**
         * 组装提交参数
         * @param a
         * @param traditional
         * @returns {string}
         * @memberOf oofUtil
         */
        oofUtil.param = function( a, traditional ) {
            var s = [],
                add = function( key, value ) {
                    // If value is a function, invoke it and return its value
                    value = oofUtil.isFunction( value ) ? value() : value;
                    s[ s.length ] = encodeURIComponent( key ) + "=" + encodeURIComponent( value );
                };

            // If an array was passed in, assume that it is an array of form elements.
            if ( oofUtil.isArray( a ) || ( a.jquery && !oofUtil.isPlainObject( a ) ) ) {
                // Serialize the form elements
                oofUtil.each( a, function() {
                    add( this.name, this.value );
                });

            } else {
                // If traditional, encode the "old" way (the way 1.3.2 or older
                // did it), otherwise encode params recursively.
                for ( var prefix in a ) {
                    buildParams( prefix, a[ prefix ], traditional, add );
                }
            }

            // Return the resulting serialization
            return s.join( "&" );
        }

        var rbracket = /\[\]$/;
        function buildParams( prefix, obj, traditional, add ) {
            if ( oofUtil.isArray( obj ) ) {
                // Serialize array item.
                for(var i= 0,v,c=obj.length;i<c;i++){
                    v = obj[i];
                    if ( traditional || rbracket.test( prefix ) ) {
                        // Treat each array item as a scalar.
                        add( prefix, v );

                    } else {
                        buildParams( prefix + "[" + ( typeof v === "object" ? i : "" ) + "]", v, traditional, add );
                    }
                }


            } else if ( !traditional && oofUtil.type( obj ) === "object" ) {
                // Serialize object item.
                for ( var name in obj ) {
                    buildParams( prefix + "[" + name + "]", obj[ name ], traditional, add );
                }

            } else {
                // Serialize scalar item.
                add( prefix, obj );
            }
        }

    }());

    //oofUtil.loadJs
    //oofUtil.checkLoadModules
    ;(function(){
        /**
         *
         * @param src
         * @param callback
         * @memberOf oofUtil
         */
        oofUtil.loadJs = function(src,callback){

            if(window.seajs){
                seajs.use(src,callback);
            }else{
                $.getScript(src,callback);
            }
        }

        function loadCallback(modules,callback){
            var rs = [];
            for(var i= 0,k,c=modules.length;i<c;i++){
                k = modules[i];
                rs.push(oofUtil.getNamespace(k));
            }
            callback && callback(rs);
        }

        var baseSets={
            'detectZoom':'libs/detect-zoom/detect-zoom.js',
            'oofUtil.shell':'shell.js',
            'oofUtil.cookies':'oofUtil/cookies.js',
            'oofUtil.date':'oofUtil/date.js',
            'oofUtil.localData':'oofUtil/localData.js',
            'oofUtil.mouse':'oofUtil/mouse.js',
            'oofUtil.pinyin':'oofUtil/pinyin.js',
            'oofUtil.position':'oofUtil/position.js',
            'oofUtil.stringHelper':'oofUtil/stringHelper.js',
            'oofUtil.subscribe':'oofUtil/subscribe.js',
            'oofUtil.template':'oofUtil/template.js',
            'oofUtil.title':'oofUtil/title.js',
            'oofUtil.validate':'oofUtil/validate.js',
            'oofUtil.autoToken':'ajax/autoToken.js',
            'oofUtil.baseConnect':'ajax/baseConnect.js',
            'oofUtil.bridge':'ajax/bridge.js',
            'oofUtil.fileUpload':'ajax/fileUpload.js'
        };
        var reg =  /^(http[s]?:)?\/\//i;
        /**
         *
         * @param modules
         * @param callback
         * @param sets
         * @memberOf oofUtil
         */
        oofUtil.checkLoadModules = function(modules,callback,sets){
            if(!sets) sets={};
            if(!modules){
                modules = [];
                for(var k in sets){
                    modules.push(k);
                }
            }
            var rs = [];
            var ors = []
            for(var i= 0,k,c=modules.length;i<c;i++){
                k = modules[i];
                if(!oofUtil.getNamespace(k)){
                    k = sets[k] || baseSets[k];
                    if(k){
                        if(reg.test(k)){
                            ors.push(k);
                        }else{
                            rs.push(k);
                        }
                    }
                }
            }

            while(rs.length>10){
                ors.push('//cdnassets.115.com/??'+rs.splice(0,9).join(','));
            }
            if(rs.length>0){
                ors.push('//cdnassets.115.com/??'+rs.join(','));
            }
            if(ors.length){
                oofUtil.loadJs(ors,function(){
                    loadCallback(modules,callback);
                });
            }else{
                loadCallback(modules,callback);
            }

        }
    })();

    //oofUtil.focusWindow
    ;(function(){
        /**
         * 使光标定位在指定win
         * @param win
         * @memberOf oofUtil
         */
        oofUtil.focusWindow=function(win){

            try{
                win = win || window;
                var $sel = win.jQuery('#js_oof_focus_sel__');
                if(!$sel.length){
                    $sel = win.jQuery('<select name="" id="js_oof_focus_sel__" style="position: absolute; left:-9999px; width: 10px;top:0"><option value=""></option></select>').appendTo(win.jQuery(win.document.body));
                }
                var st = Math.max((win.document.documentElement||win.document.body).scrollTop,win.document.body.scrollTop);
                $sel.css({top:10+st});
                $sel.focus();
                $sel.css({top:0});
                setTimeout(function(){
                    $sel.blur();
                },10)

            }catch(e){}
        }
    }());

    //oofUtil.loadImgSize
    ;(function(){

        /**
         * 获取图片尺寸
         * @param src
         * @param callback
         * @param loaded
         * @param notloadend
         * @memberOf oofUtil
         */
        oofUtil.loadImgSize = function(src,callback,loaded,notloadend){
            var img = new Image();
            var timer;

            function c(tf){
                try{
                    timer && clearInterval(timer);
                    img.onreadystatechange = undefined;
                    if(tf){
                        img.onload = undefined;
                        img.onerror =  undefined;
                        img.src = 'about:blank'
                    }
                }catch(e){

                }
            }

            function _(onload){
                if(!img.src || img.src=='about:blank'){
                    return ;
                }
                var tmp=callback,tmp1=loaded;
                if(img.complete){//加载完成
                    loaded = null;
                    callback = null;
                    tmp && tmp(img.width,img.height)
                    tmp1 && tmp1(img);
                    c(true);
                }
                if(img.width>0||img.height>0){ //有宽高信息了

                    callback = null;
                    tmp && tmp(img.width,img.height);
                    c(notloadend);
                }

            }
            img.onerror = function(){
                var tmp=callback,tmp1=loaded;
                loaded = null;
                callback = null;
                c(true);
                tmp && tmp(0,0);
                tmp1 && tmp1(false);
            }

            img.onload =function(){
                _(true);
            } ;
            if(!notloadend){
                img.onreadystatechange = _;
                timer = setInterval(_,30);
            }

            img.src = src;

            _();
        }
    }());

    /**
     *
     * @param v
     * @param double_encode
     * @returns {string|*}
     * @memberOf oofUtil
     */
    oofUtil.html2Text = function(v,double_encode){

            v = (v||"").toString();
            if (double_encode !== false && double_encode!=='false') {
                v = v.replace(/&/g, '&amp;');
            }
            v = v.replace(/</g, '&lt;').replace(/>/g, '&gt;');

            return v;
    }

    /**
     * 将带编码文本转为html文本
     * @param str {string} 要转换的文本
     * @returns {string|*}
     * @memberOf oofUtil
     * @function
     */
    oofUtil.text2Html = (function() {
        /**
         *
         * @type {Element}
         * $returns {function}
         */
        // Remove HTML Entities
            try{
                var element = document.createElement('div');

                function decode_HTML_entities (str) {

                    if(str && typeof str === 'string') {

                        // Escape HTML before decoding for HTML Entities
                        str = escape(str).replace(/%26/g,'&').replace(/%23/g,'#').replace(/%3B/g,';');

                        element.innerHTML = str;
                        if(element.innerText){
                            str = element.innerText;
                            element.innerText = '';
                        }else{
                            // Firefox support
                            str = element.textContent;
                            element.textContent = '';
                        }
                    }
                    return unescape(str);
                }
                return decode_HTML_entities;
            }catch(e){}

    })();

    /**
     *
     * @param stra
     * @param strb
     * @returns {*}
     * @memberOf oofUtil
     */
    oofUtil.versionCompare = function( stra, strb ) {
        var straArr = stra.split('.');
        var strbArr = strb.split('.');
        var maxLen = Math.max( straArr.length, strbArr.length );
        var result, sa, sb;
        for ( var i = 0; i < maxLen; i++ ) {
            sa = ~~straArr[i];
            sb = ~~strbArr[i];
            if(sa > sb){
                result = 1;
            }
            else if(sa < sb){
                result = -1;
            }
            else {
                result = 0;
            }
            if ( result !== 0 ) {
                return result;
            }
        }
        return result;
    }

    if(window.define){
        define('oofUtil',function(){
            return oofUtil;
        })
    }else{

    }
    //return util;
}(global));
export default global.oofUtil;
