//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//

let vm = null;
let confirming = false;
export default {
    props: ['upload_dialog','extraClass','no_header_title','width','height','title','resolve','show_action','close_resolve', 'before_close', 'before_ok', 'single_select', 'no_move', 'body_class', 'ok_title', 'cancel_title', 'title_zindex', 'zIndex' ,'arena'],
    data() {
        return {
            isShow: false,
            show_cover:false,
            wzIndex: Number(this.zIndex),
        }
    },
    computed: {
        style() {
            if(this.arena) {
                return 'position:fixed;' + 'z-index: ' +  (this.wzIndex || 1000001);
            }
            let left = (document.documentElement.clientWidth - this.width) / 2
            return 'z-index: ' +  (this.wzIndex || 1000001) + '; position: fixed; top: 140px; width: '+this.width+'px;height: '+this.height+'px;' + 'left:' + left + 'px;'
        }
    },
    watch: {
        show_cover (val) {
            if (self != top) {
                if (val) {
                    $(top.document).find('[rel="other"]').css({'zIndex': 100})
                    let maskTpl = $('<div class="dialog-back-mask" id="top-mask" style="position: fixed;z-index:99"></div>')
                    $(top.document.body).append(maskTpl)
                } else {
                    $(top.document.body).find('#top-mask').remove()
                }
            }
        }
    },
    //实例初始化最之前，无法获取到data里的数据
    beforeCreate(){

    },
    //在挂载开始之前被调用
    beforeMount(){
        vm = this;
    },
    //已成功挂载，相当ready()
    mounted(){

    },
    beforeDestroy: function() {

    },
    //相关操作事件
    methods: {
        keepShow () {
            this.show_cover = true
            this.isShow = true;
        },
        show: function () {
            if(!$('.dialog-back-mask').length) {
                this.show_cover = true;
            } else {
                if($('.dialog-box,.window-current').length) {
                    this.wzIndex = Number($('.dialog-box,.window-current').css('z-index')) + 1;
                }
                this.show_cover = false;
            }
            this.isShow = true;
            $(document).on('keydown',(e) => {
                if(e.keyCode == 27) {
                    this.close()
                }
            })
            $(window).on('resize', () => {
                if(this.arena) {
                    return false;
                }
                Util.Layer.Center($(this.$el).find('.dialog-box'),{
                    Main: false
                });
            })
        },
        confirm: function (text) {
            this.text = text
            this.promise = new Promise((resolve,reject) => {
                this.resolve = resolve
                this.reject = reject
            })
            this.isShow = true
            return this.promise
        },
        ok: function () {
            if (confirming) return;
            confirming = true;
            const doOk = () => {
                this.show_cover = false
                this.isShow = false
                if(this.resolve) {
                    this.resolve();
                }
            };
            const rel = this.before_ok ? this.before_ok() : true;
            if (rel instanceof Promise) {
                rel.then(() => {
                    confirming = false;
                    doOk();
                }).catch(() => {confirming = false;});
            } else {
                confirming = false;
                if (rel) {
                    doOk();
                }
            }
        },
        close: function (type) {
            const doClose = () => {
                this.isShow = false
                this.show_cover = false
                $(document).off('keydown')
                $(window).off('resize');
                if(this.close_resolve) {
                    this.close_resolve(type)
                }
            };
            const rel = this.before_close ? this.before_close() : true;
            if (rel instanceof Promise) {
                rel.then(() => {
                    doClose();
                }).catch(() => {});
            } else {
                doClose();
            }
        },
        hide: function () {
            this.isShow = false
            this.show_cover = false
            $(document).off('keydown')
            $(window).off('resize')
            if(this.close_resolve) {
                this.close_resolve()
            }
        }
    },
    directives: {
        mousemove: {
            inserted: function (el,binding) {
                if (vm.no_move || binding.value.arena) return false;
                let mset = {
                    ClickBox: $(el).find("[rel='title_box']"),
                    Box: $(el),
                    Outer: $(document.body)
                };
                Util.Layer.Center($(el),{
                    Main: false
                });
                Util.Mouse.MoveBox(mset);
                $(el).find("[rel='title_box']").on('mousedown','a',function(e){
                    e.stopPropagation();
                    e.preventDefault();
                })
            },
            update: function (el) {

            }
        }
    },
    template: '__template__'
}
